package dev.direct.codex;

import android.animation.ValueAnimator;
import android.graphics.*;
import android.os.SystemClock;
import android.view.*;
import android.view.animation.DecelerateInterpolator;
import android.widget.*;
import java.util.function.BooleanSupplier;

final class PullIndicator extends View {
    static final class Area extends FrameLayout {
        final PullIndicator pull;

        Area(Ui ui,View list,TextView label,BooleanSupplier allowed,Runnable load) {
            super(ui);
            addView(list,Ui.FULL,Ui.FULL);
            pull=new PullIndicator(ui,this,list,label,allowed,load);
        }

        @Override public boolean dispatchTouchEvent(MotionEvent e) {
            boolean owned=pull.dragging();
            pull.observe(e);
            if (owned) return true;
            if (pull.dragging()) {
                // End the child gesture once so reversing a pull cannot scroll away.
                MotionEvent cancel=MotionEvent.obtain(e);
                cancel.setAction(MotionEvent.ACTION_CANCEL);
                super.dispatchTouchEvent(cancel);
                cancel.recycle();
                return true;
            }
            return super.dispatchTouchEvent(e) || e.getActionMasked()==MotionEvent.ACTION_DOWN;
        }
    }

    private final View list;
    private final TextView label;
    private final BooleanSupplier allowed;
    private final Runnable load;
    private final int threshold, size, rest;
    private final Paint ink=new Paint(Paint.ANTI_ALIAS_FLAG);
    private final Path arrow=new Path();
    private final DecelerateInterpolator ease=new DecelerateInterpolator(1.5f);
    private final Runnable dismiss=this::shrink;
    private float x,y,progress,stretch;
    private boolean tracking,armed,dragging,loading,moved;
    private long released;

    PullIndicator(Ui ui, FrameLayout area, View list, TextView label, BooleanSupplier allowed,Runnable load) {
        super(ui);
        this.list=list; this.label=label; this.allowed=allowed; this.load=load;
        threshold=ui.dp(82);
        size=ui.dp(40);
        rest=ui.dp(12);
        setBackground(ui.shape(Ui.WHITE,20,0));
        setElevation(ui.dp(4));
        setVisibility(INVISIBLE);
        setImportantForAccessibility(IMPORTANT_FOR_ACCESSIBILITY_NO);
        area.addView(this,new FrameLayout.LayoutParams(size,size,Gravity.TOP|Gravity.CENTER_HORIZONTAL));
        arrow.moveTo(-4,0); arrow.lineTo(4,0); arrow.lineTo(0,4); arrow.close();
    }

    boolean dragging() {return dragging;}

    void observe(MotionEvent event) {
        // A stalled list refresh must not swallow another deliberate pull.
        if (loading && label!=null) return;
        switch (event.getActionMasked()) {
            case MotionEvent.ACTION_DOWN:
                tracking=allowed.getAsBoolean();
                moved=false;
                armed=dragging=false;
                x=event.getX(); y=event.getY();
                break;
            case MotionEvent.ACTION_MOVE:
                if (!tracking) break;
                float dy=event.getY()-y;
                if (!allowed.getAsBoolean() || (!moved &&
                    event.getEventTime()-event.getDownTime()>=ViewConfiguration.getLongPressTimeout())) {
                    cancelPull();break;
                }
                if (!dragging) {
                    if (Math.abs(event.getX()-x)>threshold*.55f) {cancelPull();break;}
                    if (Math.abs(dy)>threshold*.1f) moved=true;
                    if (list.canScrollVertically(-1) || dy<0) {
                        // Keep following the finger until the list reaches its top.
                        x=event.getX(); y=event.getY(); break;
                    }
                    if (dy<=threshold*.12f) break;
                    removeCallbacks(dismiss);
                    loading=false;
                    animate().cancel();
                    if (label!=null) label.animate().cancel();
                    setScaleX(1); setScaleY(1);
                    dragging=true;
                } else if (dy<0) {
                    // Retract fully and rebase without ending this touch.
                    y=event.getY(); dy=0;
                }
                float distance=Math.max(0,dy/threshold);
                progress=Math.min(1,distance);
                armed=distance>=1;
                if (label!=null) label.setAlpha(Math.max(0,1-progress*2));
                // Extra travel meets increasing resistance beyond the release point.
                stretch=1-1/Math.max(1,distance);
                setTranslationY(-size+(size+rest)*(progress+stretch));
                setVisibility(distance>0?VISIBLE:INVISIBLE);
                invalidate();
                break;
            case MotionEvent.ACTION_UP:
                if (tracking && armed && allowed.getAsBoolean() && !list.canScrollVertically(-1)) {
                    tracking=armed=dragging=false;
                    loading=true;
                    released=SystemClock.uptimeMillis();
                    animate().translationY(rest).setInterpolator(ease).setDuration(200).start();
                    invalidate();
                    load.run();
                } else cancelPull();
                break;
            case MotionEvent.ACTION_CANCEL:
            case MotionEvent.ACTION_POINTER_DOWN:
                cancelPull();
        }
    }

    private void cancelPull() {
        tracking=armed=false;
        if (!dragging) return;
        dragging=false;
        if (label!=null) label.animate().alpha(1).setDuration(180).start();
        animate().translationY(-size).setInterpolator(ease).setDuration(180)
            .withEndAction(()->setVisibility(INVISIBLE)).start();
    }

    void finish() {
        if (!loading) return;
        // Even cached pages should let the disc settle before it shrinks.
        postDelayed(dismiss,Math.max(0,200-(SystemClock.uptimeMillis()-released)));
    }

    private void shrink() {
        if (label!=null) label.animate().alpha(1).setDuration(160).start();
        animate().scaleX(0).scaleY(0).setDuration(160).setInterpolator(new android.view.animation.AccelerateInterpolator())
            .withEndAction(()->{loading=false;setVisibility(INVISIBLE);}).start();
    }

    @Override protected void onDetachedFromWindow() {
        removeCallbacks(dismiss);
        if (label!=null) label.animate().cancel();
        if (label!=null) label.setAlpha(1);
        animate().cancel();
        loading=tracking=dragging=armed=false;
        setVisibility(INVISIBLE);
        super.onDetachedFromWindow();
    }

    @Override protected void onDraw(Canvas canvas) {
        canvas.translate(size/2f,size/2f);
        canvas.scale(size/40f,size/40f);
        float t=loading?Math.max(0,getDrawingTime()-released):0;
        float reveal=Math.max(0,(progress-.25f)/.75f);
        float tip=reveal*Math.max(0,1-t/180);
        float start=-90+180*progress+270*stretch;
        float sweep=288*reveal;
        if (loading && ValueAnimator.areAnimatorsEnabled()) {
            // Let the tail catch the head, then grow the arc again without a seam.
            float phase=(t%1200)/1200f;
            float trim=140*(1-(float)Math.cos(phase*2*Math.PI));
            start+=t*.3f+280*(int)(t/1200)+(phase<.5f?trim:280);
            sweep-=trim;
            postInvalidateOnAnimation();
        }
        ink.setColor(Ui.GREEN);
        ink.setAlpha((int)(255*progress));
        ink.setStrokeWidth(2.6f);
        ink.setStyle(Paint.Style.STROKE);
        canvas.drawArc(-9,-9,9,9,start,sweep,false,ink);
        if (tip>0) {
            canvas.rotate(start+sweep);
            canvas.translate(9,0);
            canvas.scale(tip,tip);
            ink.setStyle(Paint.Style.FILL);
            canvas.drawPath(arrow,ink);
        }
    }
}
