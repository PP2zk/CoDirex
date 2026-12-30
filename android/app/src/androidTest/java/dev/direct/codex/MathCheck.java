package dev.direct.codex;

import android.app.Instrumentation;
import android.content.Intent;
import android.graphics.*;
import android.text.Spanned;
import android.text.style.ReplacementSpan;
import android.view.*;
import android.widget.*;
import java.util.concurrent.atomic.AtomicReference;

final class MathCheck {
    static int formulas(View view) {
        if (view instanceof TextView tv && tv.getText() instanceof Spanned s)
            return s.getSpans(0,s.length(),ReplacementSpan.class).length;
        int total=0;
        if (view instanceof ViewGroup g)
            for (int i=0;i<g.getChildCount();i++) total+=formulas(g.getChildAt(i));
        return total;
    }

    static void run(Instrumentation test) {
        Ui ui=(Ui)test.startActivitySync(new Intent(test.getTargetContext(),MainActivity.class)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
        AtomicReference<Throwable> error=new AtomicReference<>();
        test.runOnMainSync(()->{
            try {
                LinearLayout row=ui.box(false);
                row.setBackgroundColor(Ui.BG);
                ui.padding(row,18,18);
                Markdown md=new Markdown(ui);
                md.render(row,"以下是加权平均值。\n\n"+
                    "\\[\n\\hat A=\\frac13 A_{\\mathrm{实际}}+\\frac23 A_{\\mathrm{预测}}\n\\]\n\n"+
                    "|示例|数值|\n|---|---:|\n|变量|$x_i$|\n\n"+
                    "行内 \\(a^2+b^2=c^2\\) 和 $\\sqrt{2}$。\n\n$$\\sum_{i=1}^n i$$");
                LinearLayout extended=ui.box(false);
                md.render(extended,"$50\\%$ 和 $\\mathfrak{g}\\xrightarrow{f}\\mathscr{F}$\n\n"+
                    "\\[\\begin{align}x&=1\\\\y&=2\\end{align}\\]\n\n"+
                    "$$\\begin{array}{*{2}{c}}1&2\\\\3&4\\end{array}$$");
                if (formulas(extended)!=4) throw new AssertionError("Extended formulas "+formulas(extended));
                if (formulas(row)!=5) throw new AssertionError("Expected 5 formulas, got "+formulas(row));
                row.addView(extended);
                String gradient="\\[\n\\nabla_\\theta\\log P_\\theta(y\\mid t)\n=\n"+
                    "\\mathbb E\\left[\n\\nabla_\\theta\\log P_\\theta(x\\mid t)\n\\mid y,t\n\\right]\n\\]";
                LinearLayout display=ui.box(false);
                md.render(display,"Given \\(x\\) and \\(y\\).\n\n"+
                    gradient+"\n\nFollowing paragraph.");
                if (formulas(display)!=3 || !(display.getChildAt(2) instanceof HorizontalScrollView))
                    throw new AssertionError("Split gradient, spans "+formulas(display));
                row.addView(display);
                LinearLayout dollars=ui.box(false);
                md.render(dollars,"$$\nx\n=\ny\n$$\n\n$$\na\n+\nb\n$$");
                if (formulas(dollars)!=2) throw new AssertionError("Split dollar math");
                LinearLayout literal=ui.box(false);
                md.render(literal,"~~~\n"+gradient+"\n~~~\n\n\\[\nunfinished\n\nTitle\n====");
                TextView last=(TextView)literal.getChildAt(literal.getChildCount()-1);
                if (formulas(literal)!=0 || !last.getText().toString().endsWith("Title") ||
                    !last.getText().toString().contains("unfinished"))
                    throw new AssertionError("Code, unfinished math or heading changed");
                row.measure(View.MeasureSpec.makeMeasureSpec(ui.dp(370),View.MeasureSpec.EXACTLY),0);
                row.layout(0,0,row.getMeasuredWidth(),row.getMeasuredHeight());
                Bitmap out=Bitmap.createBitmap(row.getWidth(),row.getHeight(),Bitmap.Config.ARGB_8888);
                row.draw(new Canvas(out));
                try (var f=ui.openFileOutput("math.png",0)) { out.compress(Bitmap.CompressFormat.PNG,100,f); }
                for (String raw:new String[]{"\\newcommand{\\probe}{x}x","\\probe","\\includegraphics{missing}",
                        "\\definecolor{probe}{rgb}{1,0,0}x","\\magnification{200}x",
                        "\\begin{array}{*{257}{c}}x\\end{array}","\\fcscore{257}"}) {
                    LinearLayout blocked=ui.box(false);
                    md.render(blocked,"$"+raw+"$");
                    if (formulas(blocked)!=0 || !((TextView)blocked.getChildAt(0)).getText().toString().equals("$"+raw+"$"))
                        throw new AssertionError("Expected literal source for "+raw);
                }
                LinearLayout wide=ui.box(false);
                md.render(wide,"$$a+b+c+d+e+f+g+h+i+j+k+l+m+n+o+p+q+r+s+t=u$$");
                wide.measure(View.MeasureSpec.makeMeasureSpec(ui.dp(280),View.MeasureSpec.EXACTLY),0);
                wide.layout(0,0,wide.getMeasuredWidth(),wide.getMeasuredHeight());
                if (!(wide.getChildAt(0) instanceof HorizontalScrollView scroll) ||
                    !scroll.canScrollHorizontally(1) || formulas(wide)!=1)
                    throw new AssertionError("Wide equation clipped");
                LinearLayout plain=ui.box(false);
                md.render(plain,"$5 and $10, `$y$`, \\$x\\$, $\\bad{x}$, \\(unfinished\n\n~~~\n$$x$$\n~~~");
                if (formulas(plain)!=0) throw new AssertionError("Non-math rendered");
            } catch (Throwable failure) { error.set(failure); }
            finally { ui.finish(); }
        });
        if (error.get()!=null) throw new AssertionError(error.get());
    }
}
