package dev.direct.codex;

import android.graphics.*;
import android.graphics.drawable.Drawable;
import android.icu.text.BreakIterator;
import android.text.Layout;
import android.text.Spanned;
import android.text.style.ClickableSpan;
import android.view.*;
import android.widget.TextView;

/** One inline message selection per screen. Never activate TextView's editor or lens. */
final class MessageSelection extends ActionMode.Callback2
        implements View.OnTouchListener, View.OnAttachStateChangeListener {
    private final Ui ui;
    private TextView text,pressed;
    private boolean tap;
    private float tapX,tapY;
    private final ViewTreeObserver.OnScrollChangedListener scroll=this::reposition;
    private View overlayHost;
    private int start,end,drag;
    private float downX,downY,grabX,grabY;
    private boolean holding;
    private ActionMode mode;
    private final int[] pos=new int[2];
    private final PointF left=new PointF(),right=new PointF();
    private final Rect visible=new Rect();
    private final Runnable press=this::selectWord;

    MessageSelection(Ui ui) {this.ui=ui;}

    void bind(TextView view) {
        view.setOnTouchListener(this);
        view.setOnLongClickListener(v->{
            // Accessibility long-click, independent of the touch timer.
            clear();
            text=(TextView)v;
            if (text.length()==0) {clear();return false;}
            text.addOnAttachStateChangeListener(this);
            show(0,text.length());
            return true;
        });
    }

    boolean active() {return text!=null || pressed!=null;}

    private void reposition() {
        if (mode==null) return;
        overlay.invalidateSelf();
        mode.invalidateContentRect();
    }

    private void cancelPress() {
        if (pressed==null) return;
        pressed.removeCallbacks(press);
        if (pressed!=text) pressed.removeOnAttachStateChangeListener(this);
        pressed=null;
    }

    void clear() {
        cancelPress();
        tap=false;
        if (text==null) return;
        TextView old=text;
        text=null;
        old.getViewTreeObserver().removeOnScrollChangedListener(scroll);
        old.removeOnAttachStateChangeListener(this);
        if (old.getParent()!=null) old.getParent().requestDisallowInterceptTouchEvent(false);
        if (overlayHost!=null) overlayHost.getOverlay().remove(overlay);
        overlayHost=null;
        holding=false;
        drag=start=end=0;
        ActionMode previous=mode;
        mode=null;
        if (previous!=null) previous.finish();
    }

    @Override public void onViewAttachedToWindow(View view) {}
    @Override public void onViewDetachedFromWindow(View view) {
        if (view==text) clear();
        else if (view==pressed) cancelPress();
    }

    @Override public boolean onTouch(View view,MotionEvent e) {
        if (e.getActionMasked()==MotionEvent.ACTION_DOWN) {
            cancelPress();
            pressed=(TextView)view;
            if (pressed!=text) pressed.addOnAttachStateChangeListener(this);
            downX=e.getX();downY=e.getY();
            pressed.postDelayed(press,ViewConfiguration.getLongPressTimeout());
            return true;
        }
        if (holding && view==text) {
            if (e.getActionMasked()==MotionEvent.ACTION_MOVE) {
                int offset=text.getOffsetForPosition(e.getX(),e.getY());
                if (offset>end) show(start,offset);
                else if (offset>=0 && offset<start) show(offset,end);
            } else if (e.getActionMasked()!=MotionEvent.ACTION_POINTER_UP) {
                holding=false;
                text.getParent().requestDisallowInterceptTouchEvent(false);
            }
            return true;
        }
        if (view!=pressed) return false;
        switch(e.getActionMasked()) {
            case MotionEvent.ACTION_MOVE:
                if (moved(e)) cancelPress();
                break;
            case MotionEvent.ACTION_UP:
                ClickableSpan hit=null;
                if (!moved(e) && e.getEventTime()-e.getDownTime()<ViewConfiguration.getLongPressTimeout()) {
                    hit=linkAt(pressed,e.getX(),e.getY());
                    if (hit!=null && hit!=linkAt(pressed,downX,downY)) hit=null;
                    clear();
                } else cancelPress();
                if (hit!=null) hit.onClick(view);
                break;
            case MotionEvent.ACTION_POINTER_DOWN:
            case MotionEvent.ACTION_CANCEL: cancelPress(); break;
        }
        return true;
    }

    private boolean moved(MotionEvent e) {
        return Math.hypot(e.getX()-downX,e.getY()-downY)>ViewConfiguration.get(ui).getScaledTouchSlop();
    }

    // TextView's nearest offset can snap a tap in empty space to the last link.
    // Use the painted range so wrapping, trailing whitespace and RTL runs agree.
    private ClickableSpan linkAt(TextView text,float px,float py) {
        Layout layout=text.getLayout();
        if (layout==null || !(text.getText() instanceof Spanned spans)) return null;
        int x=(int)px-text.getTotalPaddingLeft()+text.getScrollX();
        int y=(int)py-text.getTotalPaddingTop()+text.getScrollY();
        if (y<0 || y>=layout.getHeight()) return null;
        int line=layout.getLineForVertical(y);
        if (x<layout.getLineLeft(line) || x>=layout.getLineRight(line)) return null;
        int from=layout.getLineStart(line),to=layout.getLineEnd(line);
        for (ClickableSpan link:spans.getSpans(from,to,ClickableSpan.class)) {
            Path path=new Path();
            layout.getSelectionPath(spans.getSpanStart(link),spans.getSpanEnd(link),path);
            Region hit=new Region();
            hit.setPath(path,new Region(x,y,x+1,y+1));
            if (hit.contains(x,y)) return link;
        }
        return null;
    }

    private void selectWord() {
        TextView target=pressed;
        cancelPress();
        if (target==null || !target.isAttachedToWindow() || target.getLayout()==null || target.length()==0) return;
        clear();
        text=target;
        text.addOnAttachStateChangeListener(this);
        int at=text.getOffsetForPosition(downX,downY);
        if (at<0) {clear();return;}
        Layout layout=text.getLayout();
        if (at>0 && (at==text.length() || (downX-text.getTotalPaddingLeft()<layout.getPrimaryHorizontal(at)
                && !layout.isRtlCharAt(at-1)))) at--;
        BreakIterator words=BreakIterator.getWordInstance(text.getTextLocale());
        words.setText(text.getText().toString());
        int from=words.preceding(at+1),to=words.following(at);
        holding=true;
        text.getParent().requestDisallowInterceptTouchEvent(true);
        text.performHapticFeedback(HapticFeedbackConstants.LONG_PRESS);
        show(Math.max(0,from),to<0?text.length():to);
    }

    private void show(int from,int to) {
        start=from;end=to;
        if (mode==null) {
            text.getViewTreeObserver().addOnScrollChangedListener(scroll);
            overlayHost=text.getRootView();
            overlay.setBounds(0,0,overlayHost.getWidth(),overlayHost.getHeight());
            overlayHost.getOverlay().add(overlay);
            mode=text.startActionMode(this,ActionMode.TYPE_FLOATING);
            if (mode==null) {clear();return;}
        }
        overlay.invalidateSelf();
        mode.invalidateContentRect();
    }

    // Handle hits can fall just outside the text view. Use screen coordinates
    // for both handles and convert to the text layout only for hit testing.
    boolean dispatch(MotionEvent e) {
        if (text==null || mode==null) return false;
        int action=e.getActionMasked();
        if (action==MotionEvent.ACTION_DOWN) {
            // Wait for a tap before dismissing. The parent may take over a scroll.
            tap=true;
            tapX=e.getRawX();tapY=e.getRawY();
            if (!locate()) return false;
            float x=e.getRawX(),y=e.getRawY();
            double a=Math.hypot(x-left.x,y-left.y),b=Math.hypot(x-right.x,y-right.y);
            if (Math.min(a,b)>ui.dp(18)) return false;
            tap=false;
            drag=a<b?-1:1;
            PointF point=drag<0?left:right;
            grabX=point.x-x;grabY=point.y-y-ui.dp(6);
            mode.hide(1500);
            return true;
        }
        if (drag==0) {
            if (action==MotionEvent.ACTION_CANCEL || action==MotionEvent.ACTION_POINTER_DOWN ||
                Math.hypot(e.getRawX()-tapX,e.getRawY()-tapY)>ViewConfiguration.get(ui).getScaledTouchSlop())
                tap=false;
            if (tap && action==MotionEvent.ACTION_UP && pressed==null) clear();
            return false;
        }
        if (action==MotionEvent.ACTION_MOVE) {
            text.getLocationOnScreen(pos);
            int offset=text.getOffsetForPosition(e.getRawX()+grabX-pos[0],e.getRawY()+grabY-pos[1]);
            if (offset>=0 && drag<0 && offset<end) show(offset,end);
            if (drag>0 && offset>start) show(start,offset);
        } else if (action==MotionEvent.ACTION_UP || action==MotionEvent.ACTION_CANCEL) {
            drag=0;
            mode.hide(0);
            mode.invalidateContentRect();
        }
        return true;
    }

    private boolean locate() {
        Layout layout=text.getLayout();
        if (layout==null || !text.getLocalVisibleRect(visible)) return false;
        text.getLocationOnScreen(pos);
        visible.offset(pos[0]-text.getScrollX(),pos[1]-text.getScrollY());
        int x=pos[0]+text.getTotalPaddingLeft()-text.getScrollX();
        int y=pos[1]+text.getTotalPaddingTop()-text.getScrollY();
        left.set(x+layout.getPrimaryHorizontal(start),y+layout.getLineBottom(layout.getLineForOffset(start)));
        right.set(x+layout.getPrimaryHorizontal(end),y+layout.getLineBottom(layout.getLineForOffset(end)));
        return true;
    }

    private final Drawable overlay=new Drawable(){
        final Paint paint=new Paint(Paint.ANTI_ALIAS_FLAG);
        final Path path=new Path();
        @Override public void draw(Canvas canvas) {
            if (text==null || !locate()) return;
            int x=pos[0]+text.getTotalPaddingLeft()-text.getScrollX();
            int y=pos[1]+text.getTotalPaddingTop()-text.getScrollY();
            overlayHost.getLocationOnScreen(pos);
            canvas.save();
            canvas.translate(-pos[0],-pos[1]);
            canvas.save();
            canvas.clipRect(visible);
            canvas.translate(x,y);
            text.getLayout().getSelectionPath(start,end,path);
            paint.setColor(0x5531ad91);
            canvas.drawPath(path,paint);
            canvas.restore();
            paint.setColor(Ui.GREEN);
            for (PointF point:new PointF[]{left,right}) {
                if (point.x>=visible.left && point.x<=visible.right && point.y>=visible.top && point.y<=visible.bottom)
                    canvas.drawCircle(point.x,point.y,ui.dp(5),paint);
            }
            canvas.restore();
        }
        @Override public void setAlpha(int alpha) {}
        @Override public void setColorFilter(ColorFilter filter) {}
        @Override public int getOpacity(){return PixelFormat.TRANSLUCENT;}
    };

    @Override public void onGetContentRect(ActionMode m,View v,Rect out) {
        if (text==null || text.getLayout()==null) {super.onGetContentRect(m,v,out);return;}
        Layout l=text.getLayout();
        int a=l.getLineForOffset(start),b=l.getLineForOffset(end);
        float x=l.getPrimaryHorizontal(start),y=l.getPrimaryHorizontal(end);
        out.set(a==b?(int)Math.min(x,y):0,l.getLineTop(a),a==b?(int)Math.max(x,y):l.getWidth(),l.getLineBottom(b)+ui.dp(6));
        out.offset(text.getTotalPaddingLeft(),text.getTotalPaddingTop());
    }
    @Override public boolean onCreateActionMode(ActionMode m,Menu menu) {
        menu.add(0,android.R.id.copy,0,android.R.string.copy);
        menu.add(0,android.R.id.selectAll,1,android.R.string.selectAll);
        return true;
    }
    @Override public boolean onPrepareActionMode(ActionMode m,Menu menu) {return false;}
    @Override public boolean onActionItemClicked(ActionMode m,MenuItem item) {
        if (text==null) return false;
        if (item.getItemId()==android.R.id.selectAll) show(0,text.length());
        else if (item.getItemId()==android.R.id.copy) {
            ui.copyMessage(text.getText().subSequence(start,end).toString());
            clear();
        } else return false;
        return true;
    }
    @Override public void onDestroyActionMode(ActionMode m) {
        if (mode==m) {mode=null;clear();}
    }
}
