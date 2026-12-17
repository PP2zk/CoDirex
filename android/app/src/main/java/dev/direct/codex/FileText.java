package dev.direct.codex;

import android.graphics.*;
import android.text.*;
import android.text.style.BackgroundColorSpan;
import android.view.*;
import android.view.inputmethod.EditorInfo;
import android.widget.*;
import java.io.*;
import java.nio.charset.*;

import static dev.direct.codex.Ui.*;

/** Bounded read-only text pages. Keep line numbers out of the copied text. */
final class FileText {
    private final FileViewer viewer;
    private final Ui ui;
    private final boolean markdown;
    private final int target;
    private final ScrollView scroll;
    private final LinearLayout commands,search;
    private final EditText query;
    private final TextView wrapButton,modeButton,next;
    private final Markdown renderer;
    private volatile BufferedReader reader;
    private volatile boolean closed;
    private String source="";
    private boolean render,wrap=true;
    private int startLine=1,match=-1;
    private TextView text;
    private HorizontalScrollView across;

    FileText(FileViewer viewer,boolean md,int line) {
        this.viewer=viewer;
        this.ui=viewer.ui;
        this.markdown=md;
        target=Math.max(1,line);
        renderer=new Markdown(ui);
        render=md && line<=0;
        commands=ui.fill(viewer.body,ui.box(true));
        commands.setVisibility(View.GONE);
        commands.addView(ui.icon("search","Search this page",GREEN,this::search));
        modeButton=ui.button("Source",0,GREEN,()->{render=!render;display();});
        if (md) ui.add(commands,modeButton,WRAP,WRAP,0);
        wrapButton=ui.add(commands,ui.button("Word wrap",PALE,GREEN,()->{wrap=!wrap;display();}),WRAP,WRAP,0);
        search=ui.fill(viewer.body,ui.box(true));
        search.setVisibility(View.GONE);
        query=ui.flex(search,ui.field("Find on page",false));
        query.setImeOptions(EditorInfo.IME_ACTION_SEARCH);
        query.setOnEditorActionListener((v,id,event)->{find();return true;});
        ui.add(search,ui.button("Next",0,GREEN,this::find),WRAP,WRAP,0);
        ui.add(search,ui.button("×",0,MUTED,this::search),WRAP,WRAP,0).setContentDescription("Close search");
        scroll=ui.flex(viewer.body,new ScrollView(ui));
        scroll.setFillViewport(true);
        next=ui.fill(viewer.body,ui.button("Next page",FAINT,GREEN,this::load));
        next.setVisibility(View.GONE);
    }

    private BufferedReader open() throws IOException {
        BufferedInputStream in=new BufferedInputStream(viewer.file.open());
        try { return decode(in); }
        catch (IOException error) { in.close(); throw error; }
    }

    static BufferedReader decode(BufferedInputStream in) throws IOException {
        in.mark(4);
        int a=in.read(), b=in.read(), c=in.read();
        in.reset();
        Charset encoding=StandardCharsets.UTF_8;
        int skip=0;
        if (a==0xff && b==0xfe) {encoding=StandardCharsets.UTF_16LE;skip=2;}
        else if (a==0xfe && b==0xff) {encoding=StandardCharsets.UTF_16BE;skip=2;}
        else if (a==0xef && b==0xbb && c==0xbf) skip=3;
        while (skip-->0) in.read();
        return new BufferedReader(new InputStreamReader(in,encoding.newDecoder()));
    }

    void load() {
        commands.setVisibility(View.GONE);
        search.setVisibility(View.GONE);
        scroll.removeAllViews();
        TextView status=ui.label("Loading…",15,MUTED,false);
        status.setGravity(Gravity.CENTER);
        scroll.addView(status);
        next.setVisibility(View.GONE);
        viewer.network.execute(()->{
            try {
                BufferedReader in=reader;
                int line=startLine;
                if (in==null) in=reader=open();
                else for (int i=0;i<source.length();i++) if(source.charAt(i)=='\n') line++;
                // Read bounded pages even for logs consisting of one giant line.
                StringBuilder out=new StringBuilder();
                int first=line;
                boolean end=false;
                while (!closed && out.length()<128*1024) {
                    int ch=in.read();
                    if (ch<0) {end=true;break;}
                    if (ch==0) throw new MalformedInputException(1);
                    if (ch=='\r') {
                        in.mark(1);
                        if (in.read()!='\n') in.reset();
                        ch='\n';
                    }
                    if (ch=='\n') line++;
                    out.append((char)ch);
                    if (line<target && out.length()>32768 && ch=='\n') {
                        out.setLength(0);
                        first=line;
                    }
                    if (out.length()>96000 && ch=='\n' && line>target) break;
                }
                if (!closed && !end) {
                    if (out.length()>0 && Character.isHighSurrogate(out.charAt(out.length()-1))) {
                        int low=in.read();
                        if (low>=0) out.append((char)low);
                    }
                    in.mark(1);
                    end=in.read()<0;
                    if (!end) in.reset();
                }
                if (closed || end) in.close();
                String page=out.toString();
                boolean complete=end && first==1;
                if (complete && markdown) renderer.prepare(page);
                int base=first;
                boolean more=!end;
                viewer.update(()->{
                    source=page;
                    startLine=base;
                    render=render && complete;
                    modeButton.setVisibility(complete?View.VISIBLE:View.GONE);
                    commands.setVisibility(View.VISIBLE);
                    next.setVisibility(more?View.VISIBLE:View.GONE);
                    display();
                });
            } catch (Exception error) {
                viewer.update(()->viewer.failed(error instanceof CharacterCodingException?
                    "Binary file or unsupported text encoding.":"Could not read this file."));
            }
        });
    }

    private void display() {
        ui.releaseMessage();
        scroll.removeAllViews();
        scroll.scrollTo(0,0);
        match=-1;
        across=null;
        modeButton.setText(render?"Source":"Preview");
        wrapButton.setVisibility(render?View.GONE:View.VISIBLE);
        ui.clickable(wrapButton,wrap?PALE:0,24,()->{wrap=!wrap;display();});
        if (render) {
            search.setVisibility(View.GONE);
            LinearLayout blocks=ui.box(false);
            ui.padding(blocks,18,14);
            scroll.addView(blocks,FULL,WRAP);
            renderer.render(blocks,source);
            return;
        }
        int count=1;
        for(int i=0;i<source.length();i++) if(source.charAt(i)=='\n') count++;
        int[] lines=new int[count];
        for(int i=0,n=1;i<source.length();i++) if(source.charAt(i)=='\n') lines[n++]=i+1;
        Paint number=new Paint(Paint.ANTI_ALIAS_FLAG);
        number.setColor(MUTED);
        number.setTextAlign(Paint.Align.RIGHT);
        number.setTypeface(Typeface.MONOSPACE);
        number.setTextSize(12*ui.getResources().getDisplayMetrics().scaledDensity);
        int gutter=(int)number.measureText(Integer.toString(startLine+count))+ui.dp(24);
        text=new TextView(ui) {
            @Override protected void onDraw(Canvas canvas) {
                super.onDraw(canvas);
                Layout layout=getLayout();
                if (layout==null) return;
                Rect area=canvas.getClipBounds();
                int line=layout.getLineForVertical(area.top-getTotalPaddingTop());
                int at=java.util.Arrays.binarySearch(lines,layout.getLineStart(line));
                if (at<0) at=-at-1;
                for (;at<lines.length;at++) {
                    int y=getTotalPaddingTop()+layout.getLineBaseline(layout.getLineForOffset(lines[at]));
                    if (y>area.bottom+getLineHeight()) break;
                    canvas.drawText(Integer.toString(startLine+at),gutter-ui.dp(10),y,number);
                }
            }
        };
        text.setTypeface(Typeface.MONOSPACE);
        text.setTextColor(TEXT);
        text.setTextSize(14);
        text.setBreakStrategy(Layout.BREAK_STRATEGY_SIMPLE);
        text.setPadding(gutter,ui.dp(12),ui.dp(14),ui.dp(18));
        text.setText(source);
        ui.selectableMessage(text);
        if (wrap) scroll.addView(text,FULL,WRAP);
        else {
            across=new HorizontalScrollView(ui);
            across.addView(text,WRAP,WRAP);
            scroll.addView(across,FULL,WRAP);
        }
        if (target>=startLine && target<startLine+count)
            highlight(lines[target-startLine],target-startLine+1<count?lines[target-startLine+1]:source.length());
    }

    private void search() {
        boolean show=search.getVisibility()!=View.VISIBLE;
        if (render) {render=false; display();}
        search.setVisibility(show?View.VISIBLE:View.GONE);
        if (show) query.requestFocus();
        else {
            text.setText(source);
            match=-1;
            ui.getSystemService(android.view.inputmethod.InputMethodManager.class)
                .hideSoftInputFromWindow(scroll.getWindowToken(),0);
        }
    }

    private void find() {
        String needle=query.getText().toString();
        if (needle.isEmpty()) return;
        int offset=match+1;
        for (int n=0;n<source.length();n++) {
            int i=(n+offset)%source.length();
            if (source.regionMatches(true,i,needle,0,needle.length())) {
                match=i;
                highlight(i,i+needle.length());
                return;
            }
        }
        ui.toast("No matches on this page.");
    }

    private void highlight(int from,int to) {
        TextView current=text;
        if (to>from && (target>1 || match>=0)) {
            SpannableString span=new SpannableString(source);
            span.setSpan(new BackgroundColorSpan(0xffffe294),from,to,Spanned.SPAN_EXCLUSIVE_EXCLUSIVE);
            current.setText(span);
        }
        current.post(()->{
            if (current!=text || !current.isAttachedToWindow()) return;
            Layout l=current.getLayout();
            if(l==null) return;
            scroll.scrollTo(0,Math.max(0,l.getLineTop(l.getLineForOffset(from))-ui.dp(32)));
            if(across!=null) across.scrollTo(Math.max(0,(int)l.getPrimaryHorizontal(from)-ui.dp(20)),0);
        });
    }

    void close() {
        closed=true;
        if(reader!=null) java.util.concurrent.CompletableFuture.runAsync(()->{
            try {reader.close();}catch(IOException ignored) {}
        });
    }
}
