package dev.direct.codex;

import android.graphics.Typeface;
import android.text.SpannableStringBuilder;
import android.text.Spanned;
import android.text.Annotation;
import android.text.TextPaint;
import android.view.View;
import java.util.function.Consumer;
import android.text.style.*;
import android.util.LruCache;
import android.view.Gravity;
import android.widget.*;

import org.commonmark.ext.gfm.tables.TableBlock;
import org.commonmark.ext.gfm.tables.TableCell;
import org.commonmark.ext.gfm.tables.TableHead;
import org.commonmark.ext.gfm.tables.TablesExtension;
import org.commonmark.node.*;
import org.commonmark.parser.Parser;
import org.commonmark.parser.IncludeSourceSpans;

import java.util.Collections;

import static dev.direct.codex.Ui.*;

/** Render untrusted replies as native, selectable text. Mermaid previews are offline bitmaps. */
final class Markdown {
    private final Ui ui;
    private static Parser.Builder builder() {
        return Parser.builder().customInlineContentParserFactory(new Equation.Factory())
            .extensions(Collections.singletonList(TablesExtension.create()));
    }

    private final Parser parser=builder().build();
    private final LruCache<String,Node> documents=new LruCache<>(256*1024) {
        @Override protected int sizeOf(String source, Node node) { return source.length()+128; }
        @Override protected Node create(String source) {
            if (source.indexOf('\n')>=0 && (source.contains("\\[") || source.contains("$$")))
                return builder().includeSourceSpans(IncludeSourceSpans.BLOCKS)
                    .customBlockParserFactory(new Equation.Blocks(source)).build().parse(source);
            return parser.parse(source);
        }
    };

    Markdown(Ui ui) { this.ui=ui; }

    void prepare(String text) { documents.get(text); }

    void render(LinearLayout wrap, String source) { render(wrap,source,null); }

    void render(LinearLayout wrap, String source,Consumer<String> open) {
        Node root=documents.get(source);
        SpannableStringBuilder prose=new SpannableStringBuilder();
        for (Node block=root.getFirstChild();block!=null;block=block.getNext()) {
            if (block instanceof Paragraph && block.getFirstChild() instanceof Equation eq &&
                eq.display && eq.getNext()==null) {
                flush(wrap,prose,open);
                if (wrap.getChildCount()>0) ui.gap(wrap,12);
                append(prose,eq,0);
                TextView formula=text(prose,18,TEXT);
                formula.setGravity(Gravity.CENTER_HORIZONTAL);
                HorizontalScrollView scroll=ui.fill(wrap,new HorizontalScrollView(ui));
                scroll.setFillViewport(true);
                scroll.addView(formula,WRAP,WRAP);
                prose.clear();
                prose.clearSpans();
            } else if (block instanceof TableBlock || block instanceof FencedCodeBlock ||
                block instanceof IndentedCodeBlock || block instanceof ThematicBreak) {
                flush(wrap,prose,open);
                if (wrap.getChildCount()>0) ui.gap(wrap,12);
                if (block instanceof TableBlock) table(wrap,block,open);
                else if (block instanceof ThematicBreak) ui.line(wrap);
                else code(wrap,block);
            } else {
                if (prose.length()>0) prose.append("\n\n");
                append(prose,block,0);
            }
        }
        flush(wrap,prose,open);
        if (wrap.getChildCount()==0) ui.fill(wrap,text(source,16,TEXT));
    }

    private TextView text(CharSequence content,int size,int color) {
        TextView view=ui.label("",size,color,false);
        ui.selectableMessage(view);
        view.setText(content);
        view.setLineSpacing(ui.dp(2),1.14f);
        return view;
    }

    private static void link(SpannableStringBuilder out,int start,int end,String target,Consumer<String> open) {
        if (start>=end || !LinkTargets.supported(target)) return;
        out.setSpan(new ClickableSpan() {
            @Override public void onClick(View source) { open.accept(target); }
            @Override public void updateDrawState(TextPaint paint) {
                paint.setColor(GREEN);
                paint.setUnderlineText(true);
            }
        },start,end,Spanned.SPAN_EXCLUSIVE_EXCLUSIVE);
    }

    private static void links(SpannableStringBuilder out,Consumer<String> open) {
        if (open==null) return;
        LinkTargets.scan(out.toString(),(start,end,target)->{
            // A URL-looking label or nested image must use its outer Markdown destination.
            if (out.getSpans(start,end,Annotation.class).length==0 && out.getSpans(start,end,ReplacementSpan.class).length==0)
                link(out,start,end,target,open);
        });
        for (Annotation a:out.getSpans(0,out.length(),Annotation.class)) {
            link(out,out.getSpanStart(a),out.getSpanEnd(a),a.getValue(),open);
            out.removeSpan(a);
        }
    }

    private void flush(LinearLayout wrap,SpannableStringBuilder out,Consumer<String> open) {
        if (out.length()==0) return;
        if (wrap.getChildCount()>0) ui.gap(wrap,12);
        links(out,open);
        ui.fill(wrap,text(out,16,TEXT));
        out.clear();
        out.clearSpans();
    }

    private void span(SpannableStringBuilder out,Object style,int start) {
        if (out.length()>start) out.setSpan(style,start,out.length(),Spanned.SPAN_EXCLUSIVE_EXCLUSIVE);
    }

    private void append(SpannableStringBuilder out,Node n,int depth) {
        int start=out.length();
        if (n instanceof Text t) out.append(t.getLiteral());
        else if (n instanceof Equation eq) {
            ReplacementSpan math=eq.render(ui.getResources().getDisplayMetrics().scaledDensity*(eq.display?18:16),TEXT);
            if (math==null) out.append(eq.source);
            else {
                out.append(eq.source.replace('\n',' '));
                span(out,math,start);
            }
        } else if (n instanceof SoftLineBreak || n instanceof HardLineBreak) out.append('\n');
        else if (n instanceof HtmlInline h) out.append(h.getLiteral());
        else if (n instanceof HtmlBlock h) out.append(h.getLiteral());
        else if (n instanceof Code || n instanceof FencedCodeBlock || n instanceof IndentedCodeBlock) {
            out.append(literal(n));
            span(out,new TypefaceSpan("monospace"),start);
            span(out,new RelativeSizeSpan(.93f),start);
            span(out,new BackgroundColorSpan(0xffe6eeeb),start);
        } else if (n instanceof ListBlock) {
            int number=n instanceof OrderedList ol && ol.getMarkerStartNumber()!=null ? ol.getMarkerStartNumber():1;
            for (Node item=n.getFirstChild();item!=null;item=item.getNext()) {
                if (item.getPrevious()!=null) out.append('\n');
                int line=out.length();
                for (int i=0;i<depth;i++) out.append("    ");
                out.append(n instanceof OrderedList ? (number++)+".  " : "•  ");
                span(out,new ForegroundColorSpan(GREEN),line);
                append(out,item,depth+1);
            }
        } else {
            for (Node child=n.getFirstChild();child!=null;child=child.getNext()) {
                if (child.getPrevious()!=null && child instanceof Block) out.append('\n');
                append(out,child,depth);
            }
            if (n instanceof Heading h) {
                span(out,new StyleSpan(Typeface.BOLD),start);
                span(out,new RelativeSizeSpan(h.getLevel()==1?1.42f:h.getLevel()==2?1.25f:1.1f),start);
            } else if (n instanceof StrongEmphasis) span(out,new StyleSpan(Typeface.BOLD),start);
            else if (n instanceof Emphasis) span(out,new StyleSpan(Typeface.ITALIC),start);
            else if (n instanceof BlockQuote) {
                span(out,new QuoteSpan(GREEN),start);
                span(out,new ForegroundColorSpan(MUTED),start);
            } else if (n instanceof Link || n instanceof Image) {
                String url=n instanceof Link link?link.getDestination():((Image)n).getDestination();
                span(out,new ForegroundColorSpan(GREEN),start);
                if (!url.isEmpty() && !url.contentEquals(out.subSequence(start,out.length()))) {
                    int suffix=out.length();
                    out.append(" (").append(url).append(')');
                    span(out,new ForegroundColorSpan(MUTED),suffix);
                    span(out,new RelativeSizeSpan(.87f),suffix);
                }
                if (out.length()>start) {
                    for (Annotation nested:out.getSpans(start,out.length(),Annotation.class)) out.removeSpan(nested);
                    span(out,new Annotation("link",url),start);
                }
            }
        }
    }

    private String literal(Node n) {
        if (n instanceof Code c) return c.getLiteral();
        String s=n instanceof FencedCodeBlock f?f.getLiteral():((IndentedCodeBlock)n).getLiteral();
        return s.endsWith("\n")?s.substring(0,s.length()-1):s;
    }

    private void code(LinearLayout wrap,Node n) {
        LinearLayout box=ui.fill(wrap,ui.box(false));
        box.setBackground(ui.shape(0xff192d2b,14,0));
        box.setPadding(ui.dp(14),0,ui.dp(4),ui.dp(12));
        String content=literal(n);
        String language=n instanceof FencedCodeBlock f?f.getInfo():"";
        LinearLayout header=ui.fill(box,ui.box(true));
        ui.flex(header,ui.single(language,12,0xffa6d5cb,true));
        header.addView(ui.icon("copy","Copy block",0xffa6d5cb,()->ui.copyMessage(content)));
        TextView code=text(content,14,0xfff2faf6);
        code.setPadding(0,0,ui.dp(10),0);
        code.setTypeface(Typeface.MONOSPACE);
        HorizontalScrollView source=ui.fill(box,new HorizontalScrollView(ui));
        source.addView(code,WRAP,WRAP);
        if (!(n instanceof FencedCodeBlock fence) || fence.getClosingFenceLength()==null ||
            !"mermaid".equalsIgnoreCase(language.trim()) || content.isEmpty() || content.length()>50000) return;

        ImageView preview=ui.fill(box,new ImageView(ui));
        preview.setAdjustViewBounds(true);
        preview.setMaxHeight(ui.dp(480));
        preview.setContentDescription("Open Mermaid diagram");
        preview.setBackground(ui.shape(WHITE,8,0));
        ui.padding(preview,6,6);
        source.setVisibility(View.GONE);
        preview.setVisibility(View.GONE);
        TextView loading=ui.fill(box,ui.single("Rendering diagram…",13,0xffa6d5cb,false));
        ui.padding(loading,0,16);
        TextView toggle=ui.single("Code",13,0xffa6d5cb,true);
        ui.padding(toggle,10,10);
        toggle.setVisibility(View.GONE);
        header.addView(toggle,1);
        ui.clickable(toggle,0,8,()->{
            boolean diagram=preview.getVisibility()!=View.VISIBLE;
            preview.setVisibility(diagram?View.VISIBLE:View.GONE);
            source.setVisibility(diagram?View.GONE:View.VISIBLE);
            toggle.setText(diagram?"Code":"Diagram");
        });
        ui.diagrams.request(box,content,bitmap->{
            loading.setVisibility(View.GONE);
            if (bitmap==null) {
                source.setVisibility(View.VISIBLE);
                return;
            }
            preview.setImageBitmap(bitmap);
            preview.setOnClickListener(v->PhotoViewer.open(ui,"Mermaid",false,bitmap,Runnable::run,()->bitmap));
            box.setPadding(ui.dp(10),0,ui.dp(10),ui.dp(10));
            toggle.setVisibility(View.VISIBLE);
            preview.setVisibility(View.VISIBLE);
        });
    }

    private void table(LinearLayout wrap,Node block,Consumer<String> open) {
        HorizontalScrollView scroll=ui.fill(wrap,new HorizontalScrollView(ui));
        scroll.setFillViewport(true);
        TableLayout table=new TableLayout(ui);
        table.setStretchAllColumns(true);
        scroll.addView(table,WRAP,WRAP);
        for (Node section=block.getFirstChild();section!=null;section=section.getNext()) {
            for (Node tr=section.getFirstChild();tr!=null;tr=tr.getNext()) {
                TableRow row=new TableRow(ui);
                row.setBackgroundColor(section instanceof TableHead?PALE:table.getChildCount()%2==0?FAINT:WHITE);
                table.addView(row);
                for (Node td=tr.getFirstChild();td!=null;td=td.getNext()) {
                    TableCell cell=(TableCell)td;
                    SpannableStringBuilder out=new SpannableStringBuilder();
                    append(out,cell,0);
                    links(out,open);
                    TextView value=text(out,14,cell.isHeader()?GREEN:TEXT);
                    if (cell.isHeader()) value.setTypeface(Typeface.DEFAULT_BOLD);
                    value.setMaxWidth(ui.dp(232));
                    if (cell.getAlignment()==TableCell.Alignment.RIGHT) value.setGravity(Gravity.END);
                    if (cell.getAlignment()==TableCell.Alignment.CENTER) value.setGravity(Gravity.CENTER_HORIZONTAL);
                    ui.padding(value,12,9);
                    row.addView(value);
                }
            }
        }
    }
}
