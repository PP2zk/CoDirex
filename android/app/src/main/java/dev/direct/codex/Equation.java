package dev.direct.codex;

import android.graphics.Canvas;
import android.graphics.Paint;
import android.text.style.ReplacementSpan;
import org.commonmark.node.CustomNode;
import org.commonmark.parser.beta.*;
import java.util.Arrays;
import java.util.HashSet;
import java.util.Set;
import java.util.regex.Pattern;
import org.scilab.forge.jlatexmath.MacroInfo;
import org.scilab.forge.jlatexmath.TeXFormula;
import org.scilab.forge.jlatexmath.TeXParser;
import ru.noties.jlatexmath.JLatexMathDrawable;

/** Consume delimiters before CommonMark unescapes brackets, leaving code spans alone. */
final class Equation extends CustomNode {
    final String source, tex;
    final boolean display;

    private Equation(String source,String tex,boolean display) {
        this.source=source;
        this.tex=tex;
        this.display=display;
    }

    static final class Factory implements InlineContentParserFactory {
        public Set<Character> getTriggerCharacters() { return new HashSet<>(Arrays.asList('\\','$')); }
        public InlineContentParser create() { return state->parse(state.scanner()); }
    }

    private static ParsedInline parse(Scanner s) {
        Position start=s.position();
        String close;
        if (s.next("\\[")) close="\\]";
        else if (s.next("\\(")) close="\\)";
        else if (s.next("$$")) close="$$";
        else if (s.next('$') && !Character.isWhitespace(s.peek())) close="$";
        else return ParsedInline.none();
        boolean display=close.equals("\\]") || close.equals("$$");
        Position body=s.position();
        for (int i=0;i<2048 && s.hasNext();i++) {
            Position end=s.position();
            if (s.next(close)) {
                String raw=s.getSource(body,end).getContent();
                if (raw.trim().isEmpty() || (close.equals("$") &&
                    (Character.isWhitespace(raw.charAt(raw.length()-1)) || Character.isDigit(s.peek()))))
                    return ParsedInline.none();
                return ParsedInline.of(new Equation(s.getSource(start,s.position()).getContent(),
                    raw.trim(),display),s.position());
            }
            if (s.peek()=='`') break;
            if (!display && s.peek()=='\n') break;
            if (s.next('\\') && !s.hasNext()) break;
            s.next();
        }
        return ParsedInline.none();
    }

    // JLaTeXMath 0.2 has one process-wide registry. Guard the actual dispatch,
    // including commands reached through built-in macro and environment expansion.
    private static final class Guard extends MacroInfo {
        private final MacroInfo original;
        private final String name;

        private Guard(String name,MacroInfo original) {
            super(original.nbArgs);
            this.original=original;
            this.name=name;
            hasOptions=original.hasOptions;
            posOpts=original.posOpts;
        }

        static {
            new TeXFormula(); // Initialize the built-ins before wrapping their handlers.
            for (String name:("newcommand renewcommand newenvironment renewenvironment "+
                "includegraphics jlmDynamic jlmXML jlmExternalFont definecolor DeclareMathSizes magnification "+
                "fcscore multicolumn hdotsfor roman Roman array@@env").split(" ")) {
                MacroInfo handler=MacroInfo.Commands.get(name);
                if (handler!=null) MacroInfo.Commands.put(name,new Guard(name,handler));
            }
        }

        static JLatexMathDrawable build(String tex,float size,int color) {
            return JLatexMathDrawable.builder(tex).textSize(size).color(color).build();
        }

        @Override public Object invoke(TeXParser parser,String[] args) {
            switch (name) {
                case "array@@env":
                    // MatrixAtom repeatedly expands *{n}{spec} before measuring the result.
                    if (args[1].contains("*")) {
                        var repeat=REPEAT.matcher(args[1]);
                        int end=0, total=0;
                        while (repeat.find()) {
                            if (args[1].substring(end,repeat.start()).contains("*")) throw new IllegalArgumentException();
                            total+=Integer.parseInt(repeat.group(1))*repeat.group(2).length();
                            end=repeat.end();
                        }
                        if (total>256 || args[1].substring(end).contains("*")) throw new IllegalArgumentException();
                    }
                    break;
                case "roman": case "Roman": case "fcscore": case "multicolumn": case "hdotsfor":
                    int n=Integer.parseInt(args[1].trim());
                    if (n<0 || n>(name.equalsIgnoreCase("roman")?39999:256)) throw new IllegalArgumentException();
                    if (name.equals("hdotsfor") && args[2]!=null && !(Float.parseFloat(args[2])>=0.1f))
                        throw new IllegalArgumentException();
                    break;
                default:
                    throw new IllegalArgumentException("Unsafe TeX operation");
            }
            return original.invoke(parser,args);
        }

        private static final Pattern REPEAT=Pattern.compile("\\*\\s*\\{(\\d{1,3})\\}\\s*\\{([^{}*]+)\\}");
    }

    // A document may be rebound repeatedly while a reply streams. Cache only its own layout.
    private ReplacementSpan cached;
    private float cachedSize;
    private int cachedColor;

    ReplacementSpan render(float size,int color) {
        if (cachedSize!=size || cachedColor!=color) {
            cached=layout(size,color);
            cachedSize=size;
            cachedColor=color;
        }
        return cached;
    }

    private ReplacementSpan layout(float size,int color) {
        try {
            var image=Guard.build(tex,size,color);
            int w=image.getIntrinsicWidth(), h=image.getIntrinsicHeight(), depth=image.icon().getIconDepth();
            if (w<=0 || h<=0 || w>size*256 || h>size*32) return null;
            return new ReplacementSpan() {
                public int getSize(Paint p,CharSequence text,int start,int end,Paint.FontMetricsInt fm) {
                    if (fm!=null) {
                        fm.top=fm.ascent=Math.min(fm.ascent,depth-h);
                        fm.bottom=fm.descent=Math.max(fm.descent,depth);
                    }
                    return w;
                }
                public void draw(Canvas c,CharSequence text,int start,int end,float x,int top,int y,int bottom,Paint p) {
                    int save=c.save();
                    try {
                        c.translate(x,y+depth-h);
                        image.draw(c);
                    } finally { c.restoreToCount(save); }
                }
            };
        } catch (RuntimeException | StackOverflowError invalid) {
            return null;
        }
    }
}
