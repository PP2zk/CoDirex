package dev.direct.codex;

import android.net.Uri;
import android.webkit.*;
import java.io.*;
import java.nio.charset.StandardCharsets;
import java.util.*;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.regex.*;
import okhttp3.Response;

/** A private virtual origin keeps browser URL resolution without exposing a file or network bridge. */
final class LocalPreview extends WebViewClient {
    interface Source { Response get(String asset,long start) throws IOException; }
    private static final String ORIGIN="https://preview.invalid/";
    private static final String CSP="default-src 'none'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; "+
        "media-src 'self' data:; font-src 'self' data:; base-uri 'self'; form-action 'none'";
    private static final Pattern DRIVE=Pattern.compile(
        "(?i)((?:\\b(?:src|href|poster|srcset)\\s*=|url\\(\\s*|@import\\s+|,\\s*)\\s*['\"]?)(?:file:/{1,3}|/)?([a-z]:[/\\\\][^'\"<>),]*)");
    private static final Pattern RANGE=Pattern.compile("bytes=(\\d+)-");
    private final AtomicBoolean warned=new AtomicBoolean();
    private final String path;
    private final Source source;
    private final Ui ui;

    private LocalPreview(Ui ui,String path,Source source) {
        this.ui=ui;
        this.path=path;
        this.source=source;
    }

    static WebView create(FileViewer viewer) {
        WebView view=create(viewer.ui,viewer.file);
        view.setDownloadListener((url,agent,disposition,type,length)->{
            String path=localPath(Uri.parse(url));
            if (path==null || path.equals(viewer.file.path)) {
                viewer.ui.toast("Only media on the paired computer can be saved here.");
                return;
            }
            viewer.ui.documents.saveMedia(viewer,path);
        });
        return view;
    }

    static String localPath(Uri uri) {
        if (!uri.toString().startsWith(ORIGIN)) return null;
        String path=uri.getPath();
        return path==null || path.length()<=1?null:path.substring(1);
    }

    static WebView create(Ui ui,RemoteFile file) { return create(ui,file.path,file::preview); }
    static WebView create(Ui ui,String path,Source source) {
        WebView view=new WebView(ui);
        WebSettings settings=view.getSettings();
        settings.setJavaScriptEnabled(false);
        settings.setAllowFileAccess(false);
        settings.setAllowContentAccess(false);
        settings.setBlockNetworkLoads(true);
        settings.setCacheMode(WebSettings.LOAD_NO_CACHE);
        settings.setBuiltInZoomControls(true);
        settings.setDisplayZoomControls(false);
        settings.setUseWideViewPort(true);
        settings.setLoadWithOverviewMode(true);
        view.setWebViewClient(new LocalPreview(ui,path,source));
        view.loadUrl(ORIGIN+Uri.encode(path,"/:"));
        return view;
    }

    @Override public boolean shouldOverrideUrlLoading(WebView view,WebResourceRequest request) {
        Uri u=request.getUrl();
        return !ORIGIN.concat(Uri.encode(path,"/:")).equals(u.buildUpon().fragment(null).build().toString());
    }

    static InputStream rewrite(InputStream stream) throws IOException {
        ByteArrayOutputStream bytes=new ByteArrayOutputStream();
        byte[] buf=new byte[16384];
        for (int n;(n=stream.read(buf))!=-1;) {
            if (bytes.size()+n>8*1024*1024) throw new IOException("Document too large to preview.");
            bytes.write(buf,0,n);
        }
        Matcher ref=DRIVE.matcher(bytes.toString("UTF-8"));
        StringBuffer out=new StringBuffer();
        while (ref.find()) ref.appendReplacement(out,Matcher.quoteReplacement(
            ref.group(1)+ORIGIN+ref.group(2).replace('\\','/')));
        ref.appendTail(out);
        return new ByteArrayInputStream(out.toString().getBytes(StandardCharsets.UTF_8));
    }

    private static WebResourceResponse blocked() {
        return new WebResourceResponse("text/plain","UTF-8",403,"Unavailable",Collections.emptyMap(),
            new ByteArrayInputStream("Preview unavailable.".getBytes(StandardCharsets.UTF_8)));
    }

    @Override public WebResourceResponse shouldInterceptRequest(WebView view,WebResourceRequest request) {
        Uri u=request.getUrl();
        String local=localPath(u);
        if (local==null || !"GET".equals(request.getMethod())) return blocked();
        boolean main=path.equals(local);
        if (request.isForMainFrame()!=main || local.equals("favicon.ico")) return blocked();
        try {
            long start=-1;
            for (Map.Entry<String,String> h:request.getRequestHeaders().entrySet()) {
                if ("Range".equalsIgnoreCase(h.getKey())) {
                    Matcher m=RANGE.matcher(h.getValue());
                    if (m.matches()) start=Long.parseLong(m.group(1));
                }
            }
            Response r=source.get(main?null:local,start);
            String mime=RemoteFile.type(r);
            Map<String,String> headers=new HashMap<>();
            headers.put("Cache-Control","no-store");
            headers.put("Content-Security-Policy",CSP);
            headers.put("X-Content-Type-Options","nosniff");
            InputStream data=r.body().byteStream();
            boolean markup=mime.equals("text/html") || mime.equals("image/svg+xml") || mime.equals("text/css");
            if (markup) {
                try (r) { data=rewrite(data); }
            } else {
                for (String key:new String[]{"Content-Length","Content-Range","Accept-Ranges"})
                    if (r.header(key)!=null) headers.put(key,r.header(key));
            }
            if (start>0 && r.code()==206 && !markup) data=positioned(data,start);
            return new WebResourceResponse(mime,markup?"UTF-8":null,r.code(),r.code()==206?"Partial Content":"OK",headers,data);
        } catch (IOException | RuntimeException e) {
            if (main || warned.compareAndSet(false,true))
                ui.runOnUiThread(()->{ if (view.isAttachedToWindow())
                    ui.toast(main?"Cannot display this document. "+e.getMessage():"Some local resources could not be loaded."); });
            return blocked();
        }
    }

    // Some WebViews seek the stream to the requested HTTP offset before reading.
    // The PC already applied that offset for 206. Only acknowledge an initial matching seek.
    static InputStream positioned(InputStream stream,long start) {
        return new FilterInputStream(stream) {
            boolean initial=true;
            @Override public long skip(long n) throws IOException {
                if (n<=0) return 0;
                boolean applied=initial && n==start;
                initial=false;
                return applied?n:super.skip(n);
            }
            @Override public int read() throws IOException {
                initial=false;
                return super.read();
            }
            @Override public int read(byte[] buf,int off,int len) throws IOException {
                if (len>0) initial=false;
                return super.read(buf,off,len);
            }
        };
    }
}
