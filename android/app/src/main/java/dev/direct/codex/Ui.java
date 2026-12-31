package dev.direct.codex;

import android.app.Activity;
import android.content.res.ColorStateList;
import android.graphics.*;
import android.graphics.drawable.*;
import android.text.*;
import android.view.*;
import android.widget.*;

abstract class Ui extends Activity {
    static final int BG = 0xfffafaf8, WHITE = 0xffffffff, TEXT = 0xff172421, MUTED = 0xff62716d,
        GREEN = 0xff076454, PALE = 0xffdeeee8, LINE = 0xffdfe5e1, RED = 0xffa8302b, FAINT = 0xfff0f2ef;
    static final int FULL = ViewGroup.LayoutParams.MATCH_PARENT, WRAP = ViewGroup.LayoutParams.WRAP_CONTENT;
    LinearLayout root;
    final Diagrams diagrams=new Diagrams(this);

    @Override protected void onDestroy() {
        diagrams.close();
        super.onDestroy();
    }

    final FileActions documents=new FileActions(this);

    int dp(int size) { return Math.round(getResources().getDisplayMetrics().density * size); }

    void padding(View v, int x, int y) { v.setPadding(dp(x),dp(y),dp(x),dp(y)); }

    GradientDrawable shape(int color, int radius, int stroke) {
        GradientDrawable bg = new GradientDrawable();
        bg.setCornerRadius(dp(radius));
        bg.setColor(color);
        if (stroke != 0) bg.setStroke(dp(1), stroke);
        return bg;
    }

    void clickable(View view, int color, int radius, Runnable action) {
        view.setBackground(new RippleDrawable(ColorStateList.valueOf(0x25098570),
            shape(color, radius, 0), shape(WHITE, radius, 0)));
        view.setOnClickListener(v -> action.run());
        view.setFocusable(true);
    }

    LinearLayout box(boolean horizontal) {
        LinearLayout l = new LinearLayout(this);
        l.setOrientation(horizontal ? LinearLayout.HORIZONTAL : LinearLayout.VERTICAL);
        if (horizontal) l.setGravity(Gravity.CENTER_VERTICAL);
        return l;
    }

    <T extends View> T add(LinearLayout to, T v, int width, int height, float weight) {
        to.addView(v, new LinearLayout.LayoutParams(width,height,weight));
        return v;
    }
    <T extends View> T fill(LinearLayout to, T v) { return add(to,v,FULL,WRAP,0); }
    <T extends View> T flex(LinearLayout to, T v) {
        return to.getOrientation()==LinearLayout.VERTICAL ? add(to,v,FULL,0,1) : add(to,v,0,WRAP,1);
    }
    void gap(LinearLayout to, int size) { add(to, new Space(this),dp(size),dp(size),0); }
    void line(LinearLayout to) { add(to,new View(this),FULL,1,0).setBackgroundColor(LINE); }

    TextView label(String s, int size, int color, boolean medium) {
        TextView t = new TextView(this);
        t.setText(s);
        t.setTextColor(color);
        t.setTextSize(size);
        if (medium) t.setTypeface(Typeface.create("sans-serif-medium", Typeface.NORMAL));
        t.setIncludeFontPadding(false);
        t.setLineSpacing(dp(1), 1.07f);
        t.setBreakStrategy(Layout.BREAK_STRATEGY_SIMPLE);
        return t;
    }

    TextView single(String s, int size, int color, boolean medium) {
        TextView t = label(s,size,color,medium);
        t.setSingleLine();
        t.setEllipsize(TextUtils.TruncateAt.END);
        return t;
    }

    EditText field(String hint, boolean multiline) {
        EditText t = multiline
            ? (EditText) getLayoutInflater().inflate(R.layout.message_field, null)
            : new EditText(this);
        t.setBackground(null);
        t.setTextColor(TEXT);
        t.setTextSize(16);
        t.setHint(hint);
        t.setHintTextColor(MUTED);
        t.setSingleLine(!multiline);
        t.setMaxLines(multiline ? 5 : 1);
        t.setMinHeight(dp(48));
        padding(t,12,8);
        return t;
    }

    TextView button(String text, int bg, int fg, Runnable action) {
        TextView b = label(text,15,fg,true);
        b.setGravity(Gravity.CENTER);
        clickable(b,bg,26,action);
        b.setMinHeight(dp(48));
        padding(b,14,8);
        return b;
    }

    // Simple stroke icons in a shared 24-unit coordinate system.
    View icon(String type, String description, int color, Runnable action) {
        View icon = new View(this) {
            final Paint p = new Paint(Paint.ANTI_ALIAS_FLAG);
            @Override protected void onDraw(Canvas c) {
                float u = Math.min(dp(23),Math.min(getWidth(),getHeight())) / 24f;
                c.translate((getWidth()-24*u)/2f,(getHeight()-24*u)/2f);
                c.scale(u,u);
                p.setStyle(Paint.Style.STROKE);
                p.setStrokeWidth(1.85f);
                p.setStrokeCap(Paint.Cap.ROUND);
                p.setColor(color);
                switch (type) {
                    case "copy" -> {
                        c.drawRoundRect(8,8,20,20,2.5f,2.5f,p);
                        Path back=new Path();
                        back.moveTo(5,16); back.quadTo(3,16,3,14); back.lineTo(3,6);
                        back.quadTo(3,3,6,3); back.lineTo(14,3); back.quadTo(16,3,16,5);
                        c.drawPath(back,p);
                    }
                    case "menu" -> {
                        p.setStyle(Paint.Style.FILL);
                        for (int y=5;y<20;y+=7) c.drawCircle(12,y,1.8f,p);
                    }
                    case "branch" -> {
                        c.drawCircle(6,5,2.5f,p);
                        c.drawCircle(6,19,2.5f,p);
                        c.drawCircle(18,5,2.5f,p);
                        c.drawLine(6,7.5f,6,16.5f,p);
                        Path fork=new Path();
                        fork.moveTo(6,16);
                        fork.cubicTo(6,10,18,15,18,7.5f);
                        c.drawPath(fork,p);
                    }
                    case "edit" -> {
                        Path pen=new Path();
                        pen.moveTo(4,20); pen.lineTo(5,15); pen.lineTo(16,4);
                        pen.quadTo(17,3,18,4); pen.lineTo(20,6); pen.quadTo(21,7,20,8);
                        pen.lineTo(9,19); pen.close();
                        c.drawPath(pen,p); c.drawLine(14,6,18,10,p);
                    }
                    case "mic" -> {
                        c.drawRoundRect(9,2,15,14,3,3,p);
                        c.drawArc(5,4,19,18,0,180,false,p);
                        c.drawLine(12,18,12,22,p);
                    }
                    case "photos" -> {
                        c.drawRoundRect(3,3,21,21,4,4,p);
                        c.drawCircle(9,9,1.5f,p);
                        Path hills=new Path();
                        hills.moveTo(4,19); hills.lineTo(10,13); hills.lineTo(13,16);
                        hills.lineTo(17,12); hills.lineTo(21,16);
                        c.drawPath(hills,p);
                    }
                    case "file" -> {
                        Path page=new Path();
                        page.moveTo(5,4); page.quadTo(5,2,7,2); page.lineTo(13,2);
                        page.lineTo(19,8); page.lineTo(19,20); page.quadTo(19,22,17,22);
                        page.lineTo(7,22); page.quadTo(5,22,5,20); page.close();
                        page.moveTo(13,2); page.lineTo(13,8); page.lineTo(19,8);
                        c.drawPath(page,p);
                    }
                    case "attach" -> { c.drawLine(5,12,19,12,p); c.drawLine(12,5,12,19,p); }
                    case "latest" -> {
                        if (isActivated()) {
                            p.setStyle(Paint.Style.FILL);
                            boolean animate=android.animation.ValueAnimator.areAnimatorsEnabled();
                            long frame=getDrawingTime();
                            for (int i=0;i<3;i++) {
                                float offset=animate?WorkingDots.offset(frame,i):0;
                                c.drawCircle(5+7*i,12+offset,2,p);
                            }
                            if (animate) postInvalidateOnAnimation();
                        } else {
                            c.drawLine(12,4,12,20,p);
                            c.drawLine(5,13,12,20,p);
                            c.drawLine(19,13,12,20,p);
                        }
                    }
                    case "back" -> { c.drawLine(15,5,8,12,p); c.drawLine(8,12,15,19,p); }
                    case "expand" -> { c.drawLine(6,9,12,15,p); c.drawLine(12,15,18,9,p); }
                    case "clear" -> { c.drawLine(6,6,18,18,p); c.drawLine(6,18,18,6,p); }
                    case "search" -> { c.drawCircle(10,10,6.6f,p); c.drawLine(15,15,20,20,p); }
                    case "clock" -> { c.drawCircle(12,12,9,p); c.drawLine(12,7,12,12,p); c.drawLine(12,12,16,14,p); }
                    case "send" -> { c.drawLine(12,5,12,19,p); c.drawLine(12,5,6,11,p); c.drawLine(12,5,18,11,p); }
                    case "turn" -> {
                        p.setStyle(Paint.Style.FILL);
                        if (isActivated()) {
                            p.setColor(GREEN);
                            Path play=new Path();
                            play.moveTo(6,4); play.lineTo(20,12); play.lineTo(6,20); play.close();
                            c.drawPath(play,p);
                        } else c.drawRoundRect(5,5,19,19,3,3,p);
                    }
                    case "usage" -> {
                        c.drawLine(3,21,21,21,p);
                        c.drawLine(5,16,5,11,p);
                        c.drawLine(12,16,12,4,p);
                        c.drawLine(19,16,19,8,p);
                    }
                    case "settings" -> {
                        Path gear=new Path();
                        for (int tooth=0;tooth<8;tooth++) {
                            for (int edge=0;edge<4;edge++) {
                                double angle=Math.toRadians(tooth*45+switch(edge) {
                                    case 0 -> -13;
                                    case 1 -> -8;
                                    case 2 -> 8;
                                    default -> 13;
                                });
                                float radius=(edge==1 || edge==2)?10:7.8f;
                                float x=12+radius*(float)Math.cos(angle), y=12+radius*(float)Math.sin(angle);
                                if (tooth==0 && edge==0) gear.moveTo(x,y); else gear.lineTo(x,y);
                            }
                        }
                        gear.close();
                        p.setStrokeJoin(Paint.Join.ROUND);
                        c.drawPath(gear,p);
                        c.drawCircle(12,12,3.2f,p);
                    }
                }
            }
        };
        icon.setContentDescription(description);
        if (action != null) clickable(icon,Color.TRANSPARENT,24,action);
        icon.setLayoutParams(new LinearLayout.LayoutParams(dp(48),dp(48)));
        return icon;
    }
    void enabled(View v, boolean on) { v.setEnabled(on); v.setAlpha(on ? 1f : 0.4f); }

    ListView list() {
        return configureList(new ListView(this));
    }
    ListView configureList(ListView list) {
        list.setDivider(null);
        list.setVerticalScrollBarEnabled(false);
        list.setSelector(new ColorDrawable(Color.TRANSPARENT));
        list.setClipToPadding(false);
        padding(list,12,8);
        return list;
    }

    private final MessageSelection selection=new MessageSelection(this);

    void selectableMessage(TextView source) { selection.bind(source); }
    boolean selectingMessage() { return selection.active(); }
    boolean dispatchSelection(MotionEvent event) { return selection.dispatch(event); }
    void releaseMessage() { selection.clear(); }

    @Override public boolean dispatchTouchEvent(MotionEvent event) {
        return selection.dispatch(event) || super.dispatchTouchEvent(event);
    }

    void hideKeyboard() {
        getSystemService(android.view.inputmethod.InputMethodManager.class)
            .hideSoftInputFromWindow(root.getWindowToken(),0);
    }

    void copyMessage(String text) {
        try {
            getSystemService(android.content.ClipboardManager.class)
                .setPrimaryClip(android.content.ClipData.newPlainText("Message",text));
            if (android.os.Build.VERSION.SDK_INT<33) toast("Message copied");
        } catch(RuntimeException ex) { toast("Could not copy this message. Try selecting a smaller section."); }
    }

    void toast(String text) { Toast.makeText(this,text,Toast.LENGTH_SHORT).show(); }
}
