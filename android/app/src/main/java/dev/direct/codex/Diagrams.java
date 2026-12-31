package dev.direct.codex;

import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.os.Handler;
import android.os.Looper;
import android.util.Base64;
import android.util.LruCache;
import android.view.View;
import android.webkit.*;
import java.io.IOException;
import java.util.ArrayDeque;
import java.util.concurrent.Executors;
import java.util.concurrent.ExecutorService;
import java.util.function.Consumer;
import org.json.JSONObject;
import org.json.JSONTokener;

/** One offline rasterizer per activity. Never load message HTML or expose a JavaScript bridge. */
final class Diagrams {
    private static final String BASE="https://diagram.invalid/";
    private static final String PAGE="<!doctype html><meta charset=utf-8>"+
        "<meta http-equiv=\"Content-Security-Policy\" content=\"default-src 'none'; "+
        "script-src 'self'; style-src 'unsafe-inline'; img-src data:\">"+
        "<body><script src='mermaid.min.js'></script><script src='render.js'></script></body>";
    private record Job(View card,String source,Consumer<Bitmap> show) {}
    private final Ui ui;
    private final Handler main=new Handler(Looper.getMainLooper());
    private final ExecutorService decoder=Executors.newSingleThreadExecutor();
    private final ArrayDeque<Job> queue=new ArrayDeque<>();
    private final LruCache<String,Bitmap> cache=new LruCache<>(12*1024*1024) {
        @Override protected int sizeOf(String key,Bitmap value) { return value.getAllocationByteCount(); }
    };
    private WebView engine;
    private Job active;
    private int token;
    private boolean closed;
    private final Runnable idle=this::dispose;
    private final Runnable timeout=this::fail;

    Diagrams(Ui ui) { this.ui=ui; }

    void request(View card,String source,Consumer<Bitmap> show) {
        View.OnAttachStateChangeListener listener=new View.OnAttachStateChangeListener() {
            final Job job=new Job(card,source,bitmap->{
                card.removeOnAttachStateChangeListener(this);
                show.accept(bitmap);
            });
            @Override public void onViewAttachedToWindow(View v) {
                if (closed || active==job) return;
                Bitmap hit=cache.get(source);
                if (hit!=null) job.show.accept(hit);
                else {
                    queue.add(job);
                    main.post(Diagrams.this::next);
                }
            }
            @Override public void onViewDetachedFromWindow(View v) { queue.remove(job); }
        };
        card.addOnAttachStateChangeListener(listener);
        if (card.isAttachedToWindow()) listener.onViewAttachedToWindow(card);
    }

    private void next() {
        if (closed || active!=null) return;
        main.removeCallbacks(idle);
        while ((active=queue.poll())!=null) {
            Bitmap hit=cache.get(active.source);
            if (hit==null) {
                token++;
                main.postDelayed(timeout,12000);
                try {
                    if (engine==null) start();
                    else draw();
                } catch (RuntimeException unavailable) { fail(); }
                return;
            }
            active.show.accept(hit);
        }
        main.postDelayed(idle,20000);
    }

    @android.annotation.SuppressLint("SetJavaScriptEnabled")
    private void start() {
        engine=new WebView(ui);
        WebSettings settings=engine.getSettings();
        settings.setBlockNetworkLoads(true);
        settings.setAllowContentAccess(false);
        settings.setAllowFileAccess(false);
        settings.setJavaScriptEnabled(true);
        engine.setWebViewClient(new WebViewClient() {
            @Override public boolean shouldOverrideUrlLoading(WebView view,WebResourceRequest req) { return true; }
            @Override public WebResourceResponse shouldInterceptRequest(WebView view,WebResourceRequest req) {
                String url=req.getUrl().toString();
                if (req.isForMainFrame() && "data".equals(req.getUrl().getScheme())) return null;
                if (url.equals(BASE+"mermaid.min.js") || url.equals(BASE+"render.js")) {
                    try {
                        return new WebResourceResponse("application/javascript","UTF-8",
                            ui.getAssets().open("mermaid/"+url.substring(BASE.length())));
                    } catch (IOException ignored) {}
                }
                return new WebResourceResponse("text/plain","UTF-8",null);
            }
            @Override public void onPageFinished(WebView view,String url) {
                if (engine==view && active!=null) draw();
            }
            @Override public boolean onRenderProcessGone(WebView view,RenderProcessGoneDetail detail) {
                if (engine==view) fail();
                return true;
            }
        });
        engine.setWebChromeClient(new WebChromeClient() {
            @Override public boolean onConsoleMessage(ConsoleMessage message) { return true; }
            @Override public void onReceivedTitle(WebView view,String title) {
                if (engine!=view || active==null || !("done"+token).equals(title)) return;
                int id=token;
                view.evaluateJavascript("window.result",json->{
                    if (!closed && token==id && active!=null) decoder.execute(()->{
                        Bitmap bitmap=decode(json);
                        main.post(()->{ if (token==id && active!=null) finish(bitmap); });
                    });
                });
            }
        });
        engine.loadDataWithBaseURL(BASE,PAGE,"text/html","UTF-8",null);
    }

    private void draw() {
        engine.evaluateJavascript("drawDiagram("+JSONObject.quote(active.source)+","+token+");void 0",null);
    }

    private static Bitmap decode(String json) {
        try {
            String data=(String)new JSONTokener(json).nextValue();
            byte[] bytes=Base64.decode(data,Base64.DEFAULT);
            return BitmapFactory.decodeByteArray(bytes,0,bytes.length);
        } catch (Exception ignored) { return null; }
    }

    private void finish(Bitmap bitmap) {
        main.removeCallbacks(timeout);
        Job job=active;
        active=null;
        if (bitmap!=null) cache.put(job.source,bitmap);
        job.show.accept(bitmap);
        main.post(this::next);
    }

    private void dispose() {
        WebView old=engine;
        engine=null;
        if (old!=null) old.destroy();
    }

    private void fail() {
        dispose();
        if (active!=null) finish(null);
    }

    void close() {
        closed=true;
        main.removeCallbacksAndMessages(null);
        queue.clear();
        active=null;
        decoder.shutdownNow();
        cache.evictAll();
        dispose();
    }
}
