package dev.direct.codex;

import android.animation.ValueAnimator;
import android.content.Context;
import android.graphics.*;
import android.text.TextUtils;
import android.widget.TextView;

// Highlight the latest activity without animating list layout or selectable text.
final class ProgressLine extends TextView {
    private static final int CYCLE=3000, SWEEP=1000;
    private final Matrix transform=new Matrix();
    private final LinearGradient band=new LinearGradient(-1,0,1,0,
        new int[]{Ui.MUTED,0xffb4bdb9,Ui.MUTED},null,Shader.TileMode.CLAMP);

    void update(boolean compacting,boolean visible) {
        String phase=compacting?"Compacting context":"Thinking";
        if (!phase.contentEquals(getText())) setText(phase);
        setVisibility(visible?VISIBLE:GONE);
    }

    ProgressLine(Context context,String text) {
        super(context);
        setTextColor(Ui.MUTED);
        setTextSize(14);
        setText(text);
        setIncludeFontPadding(false);
        setMaxLines(1);
        setEllipsize(TextUtils.TruncateAt.END);
    }

    @Override protected void onDraw(Canvas canvas) {
        if (!ValueAnimator.areAnimatorsEnabled() || getLayout()==null) {
            super.onDraw(canvas);
            return;
        }
        // Use frame time so a live poll cannot restart the sweep.
        long phase=getDrawingTime()%CYCLE;
        if (phase>=SWEEP) {
            super.onDraw(canvas);
            postInvalidateDelayed(CYCLE-phase);
            return;
        }
        float width=Math.min(getLayout().getLineWidth(0),getWidth()-getCompoundPaddingLeft()-getCompoundPaddingRight());
        float radius=Math.min(width*.48f,getTextSize()*4);
        transform.setScale(radius,1);
        transform.postTranslate((width+2*radius)*phase/SWEEP-radius,0);
        band.setLocalMatrix(transform);
        getPaint().setShader(band);
        super.onDraw(canvas);
        getPaint().setShader(null);
        postInvalidateOnAnimation();
    }
}
