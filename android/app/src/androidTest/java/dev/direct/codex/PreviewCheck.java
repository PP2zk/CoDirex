package dev.direct.codex;

import android.app.Instrumentation;
import android.content.Intent;
import android.graphics.*;
import android.webkit.WebView;
import java.io.*;
import java.nio.charset.StandardCharsets;
import java.util.*;
import java.util.concurrent.*;
import okhttp3.*;

final class PreviewCheck {
    static void read(Instrumentation test,Ui ui,String fixture) throws Exception {
        if (!fixture.startsWith("127.0.0.1:")) throw new AssertionError("Loopback only");
        Pc pc=new Pc(fixture,"phone",null);
        String target="report 文件.html";
        RemoteFile f=new RemoteFile(pc,"01a27dcb-abf3-7cf3-9517-000000000000","turn","reply",target);
        if (!target.equals(f.name) || f.size!=10 || !f.mime.equals("text/html")) throw new AssertionError("File metadata");
        try (android.media.MediaDataSource input=f.media(); InputStream full=f.open()) {
            byte[] buf=new byte[2];
            if (full.read()!='0' || input.readAt(8,buf,0,2)!=2 || buf[0]!='8' ||
                input.readAt(1,buf,0,1)!=1 || buf[0]!='1') throw new AssertionError("File seek");
        } finally { f.revoke(); }
        RemoteFile large=new RemoteFile(pc,"01a27dcb-abf3-7cf3-9517-000000000000","turn","reply","large.dat");
        try (android.media.MediaDataSource data=large.media()) {
            byte[] buf=new byte[2];
            for (long offset:new long[]{0,128*1024-1,12*1024*1024,0}) {
                if (data.readAt(offset,buf,0,2)!=2 || buf[0]!=17 || buf[1]!=42)
                    throw new AssertionError("Invalid bytes at "+offset);
            }
        } finally {large.revoke();}
        byte[] slice={2,3,4,5};
        try(InputStream stream=LocalPreview.positioned(new ByteArrayInputStream(slice),2)) {
            if (stream.skip(2)!=2 || stream.read()!=2 || stream.skip(2)!=2 || stream.read()!=5)
                throw new AssertionError("WebView initial range skip");
        }
        try(InputStream stream=LocalPreview.positioned(new ByteArrayInputStream(slice),2)) {
            if (stream.read()!=2 || stream.skip(2)!=2 || stream.read()!=5)
                throw new AssertionError("Already positioned WebView");
        }
        for (String ext:new String[]{"wav","mp4"}) {
            RemoteFile clip=new RemoteFile(pc,"01a27dcb-abf3-7cf3-9517-000000000000","turn","reply","clip."+ext);
            android.media.MediaPlayer player=new android.media.MediaPlayer();
            android.view.TextureView texture=new android.view.TextureView(ui);
            CountDownLatch frame=new CountDownLatch(1);
            CompletableFuture<SurfaceTexture> ready=new CompletableFuture<>();
            java.util.concurrent.atomic.AtomicInteger frames=new java.util.concurrent.atomic.AtomicInteger();
            test.runOnMainSync(()->{
                texture.setSurfaceTextureListener(new android.view.TextureView.SurfaceTextureListener(){
                    public void onSurfaceTextureAvailable(SurfaceTexture t,int w,int h){ ready.complete(t); }
                    public void onSurfaceTextureUpdated(SurfaceTexture t){ frames.incrementAndGet(); frame.countDown(); }
                    public void onSurfaceTextureSizeChanged(SurfaceTexture t,int w,int h){}
                    public boolean onSurfaceTextureDestroyed(SurfaceTexture t){ return true; }
                });
                ui.setContentView(texture);
            });
            android.view.Surface screen=new android.view.Surface(ready.get(5,TimeUnit.SECONDS));
            try (android.media.MediaDataSource data=clip.media()) {
                if (ext.equals("mp4")) player.setSurface(screen);
                player.setDataSource(data);
                player.setVolume(0,0);
                player.prepare();
                if (player.getDuration()<1900 || ("mp4".equals(ext) && player.getVideoWidth()!=640))
                    throw new AssertionError("Media metadata "+ext);
                player.start();
                if (ext.equals("mp4")) {
                    if (!frame.await(4,TimeUnit.SECONDS)) throw new AssertionError("No decoded video frame");
                    int last=0;
                    for(int sec=0;sec<14 && player.getCurrentPosition()<11700;sec++) {
                        Thread.sleep(1000);
                        int count=frames.get();
                        if (count==last) throw new AssertionError("Stalled video at "+player.getCurrentPosition());
                        last=count;
                    }
                    if (player.getCurrentPosition()<11700) throw new AssertionError("Playback did not finish");
                    for(int targetMs:new int[]{8000,2000}) {
                        CountDownLatch sought=new CountDownLatch(1);
                        player.setOnSeekCompleteListener(p->sought.countDown());
                        player.seekTo(targetMs,android.media.MediaPlayer.SEEK_CLOSEST);
                        if(!sought.await(4,TimeUnit.SECONDS)) throw new AssertionError("Seek timed out");
                        player.start();
                        int before=frames.get();
                        for (int tick=0;tick<30 && (frames.get()<=before+2 || player.getCurrentPosition()<targetMs+200);tick++)
                            Thread.sleep(100);
                        int reached=player.getCurrentPosition();
                        android.util.Log.i("PreviewTest","Seek "+targetMs+" -> "+reached+" frames "+(frames.get()-before));
                        if (frames.get()<=before+2 || reached<targetMs+200 || reached>targetMs+3200)
                            throw new AssertionError("Seek playback failed at "+targetMs+" reached "+reached+" frames "+(frames.get()-before));
                    }
                } else {
                    Thread.sleep(400);
                    if (player.getCurrentPosition()<=0) throw new AssertionError("Playback "+ext);
                }
                player.pause();
            } finally { player.release(); screen.release(); clip.revoke(); }
        }
    }

    private static void copyBlocks(Ui ui) {
        String title="I built an open-source Android app that connects directly to a desktop";
        String[] expected={title,"if (ok) {\n    run();\n}","中文  text","a\n\nb"};
        android.widget.LinearLayout row=ui.box(false);
        new Markdown(ui).render(row,"## 3. Title\n\n~~~text\n"+title+"\n~~~\n\n## 4. Body\n\n"+
            "~~~java\n"+expected[1]+"\n~~~\n\n~~~\n"+expected[2]+"\n~~~\n\n    a\n\n    b\n");
        android.content.ClipboardManager clipboard=ui.getSystemService(android.content.ClipboardManager.class);
        int count=0;
        for (int i=0;i<row.getChildCount();i++) {
            if (!(row.getChildAt(i) instanceof android.widget.LinearLayout card)) continue;
            android.view.ViewGroup header=(android.view.ViewGroup)card.getChildAt(0);
            android.view.View copy=header.getChildAt(header.getChildCount()-1);
            if (!"Copy block".contentEquals(copy.getContentDescription()) || !copy.performClick() ||
                !expected[count].contentEquals(clipboard.getPrimaryClip().getItemAt(0).getText()))
                throw new AssertionError("Copy block "+count);
            count++;
        }
        if (count!=expected.length) throw new AssertionError("Missing copy buttons");
    }

    static void run(Instrumentation test,String fixture) throws Exception {
        Ui ui=(Ui)test.startActivitySync(new Intent(test.getTargetContext(),MainActivity.class)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
        try {
            if (fixture!=null) read(test,ui,fixture);
            test.waitForIdleSync();
            test.runOnMainSync(()->copyBlocks(ui));
            test.runOnMainSync(()->{
                android.widget.LinearLayout row=ui.box(false);
                List<String> opened=new ArrayList<>();
                new Markdown(ui).render(row,"[Report](<C:/demo folder/report.html>) and https://example.org/",opened::add);
                android.widget.TextView line=(android.widget.TextView)row.getChildAt(0);
                line.measure(android.view.View.MeasureSpec.makeMeasureSpec(ui.dp(800),android.view.View.MeasureSpec.EXACTLY),0);
                line.layout(0,0,line.getMeasuredWidth(),line.getMeasuredHeight());
                for(int offset:new int[]{2, line.length()-4}) {
                    float x=line.getLayout().getPrimaryHorizontal(offset)+line.getTotalPaddingLeft();
                    float y=line.getLayout().getLineBaseline(0)+line.getTotalPaddingTop()-2;
                    for(int action:new int[]{0,1}) {
                        android.view.MotionEvent tap=android.view.MotionEvent.obtain(10,10+action,action,x,y,0);
                        line.dispatchTouchEvent(tap);
                        tap.recycle();
                    }
                }
                if(!opened.equals(Arrays.asList("C:/demo folder/report.html","https://example.org/")))
                    throw new AssertionError("Tap destinations "+opened);
            });
            check(test,ui,false);
            check(test,ui,true);
            if (fixture!=null) webMedia(test,ui,fixture);
        } finally { test.runOnMainSync(ui::finish); }
    }

    private static String inspect(Instrumentation test,WebView web,String js) throws Exception {
        CompletableFuture<String> value=new CompletableFuture<>();
        test.runOnMainSync(()->web.evaluateJavascript(js,value::complete));
        return value.get(3,TimeUnit.SECONDS);
    }

    private static void webMedia(Instrumentation test,Ui ui,String fixture) throws Exception {
        Pc pc=new Pc(fixture,"phone",null);
        RemoteFile page=new RemoteFile(pc,"01a27dcb-abf3-7cf3-9517-000000000000","turn","reply","page.html");
        if (LocalPreview.localPath(android.net.Uri.parse("https://preview.invalid.example/clip.mp4"))!=null ||
            !"C:/demo folder/test.mp4".equals(LocalPreview.localPath(android.net.Uri.parse(
                "https://preview.invalid/C:/demo%20folder/test.mp4?query=1#t=2"))))
            throw new AssertionError("Unexpected download origin or path");
        String folder=page.path.substring(0,page.path.lastIndexOf('/')+1);
        for (String name:new String[]{"clip.mp4","clip.wav"}) {
            RemoteFile media=page.embeddedMedia(folder+name);
            if (media.document!=page || !name.equals(media.name) || media.size<=0 ||
                !media.mime.startsWith(name.endsWith("mp4")?"video/":"audio/"))
                throw new AssertionError("Wrong media metadata");
            try (InputStream in=media.open()) {
                byte[] header=new byte[8];
                new DataInputStream(in).readFully(header);
                String signature=new String(header,StandardCharsets.US_ASCII);
                if (!(name.endsWith("mp4")?signature.endsWith("ftyp"):signature.startsWith("RIFF")))
                    throw new AssertionError("Wrong media bytes");
            }
        }
        try {
            page.embeddedMedia(folder+"page.html");
            throw new AssertionError("HTML accepted as a media download");
        } catch (IOException expected) {}
        WebView[] views=new WebView[1];
        test.runOnMainSync(()->{
            WebView v=views[0]=LocalPreview.create(ui,page);
            // Permit only this instrumentation process to observe the synthetic local fixture.
            v.getSettings().setJavaScriptEnabled(true);
            v.getSettings().setMediaPlaybackRequiresUserGesture(false);
            ui.setContentView(v);
        });
        WebView v=views[0];
        try {
            Thread.sleep(1000);
            inspect(test,v,"window.movie=document.querySelector('video');movie.muted=true; movie.play()");
            for(int i=0;i<14;i++){
                Thread.sleep(1000);
                String state=inspect(test,v,"[movie.currentTime,movie.paused,movie.readyState,movie.ended,movie.error?.code,movie.buffered.length?movie.buffered.end(0):0]");
                android.util.Log.i("PreviewTest",state);
                if (state.contains(",true,4,true,")) {
                    inspect(test,v,"movie.currentTime=5;movie.play()");
                    Thread.sleep(1800);
                    if ("true".equals(inspect(test,v,"movie.currentTime>5.5 && movie.currentTime<8 && !movie.paused"))) return;
                    throw new AssertionError("HTML seek failed");
                }
            }
            throw new AssertionError("HTML playback did not finish");
        } finally {
            test.runOnMainSync(()->{ui.setContentView(new android.view.View(ui));v.destroy();});
            page.revoke();
        }
    }

    static void check(Instrumentation test,Ui ui,boolean svg) throws Exception {
        Set<String> seen=ConcurrentHashMap.newKeySet();
        String root="C:/demo folder/";
        WebView[] web=new WebView[1];
        String ns="<svg xmlns='http://www.w3.org/2000/svg' ";
        String page=svg?ns+"width='100%' height='100%'><image href='../a.png' width='20' height='20'/>"+
            "<use href='file:///C:/demo%20folder/symbols.svg#tile'/></svg>":
            "<base href='../'><link rel='stylesheet' href='css/base.css'><img src='C:\\demo folder\\a.png'>"+
            "Font sample<img src='missing.png'><script>document.body.style.background='red'</script>";
        LocalPreview.Source source=(asset,start)->{
            String key=asset==null?"main":asset.substring(root.length());
            seen.add(key);
            String type="image/svg+xml";
            String text="";
            if ("main".equals(key)) { type=svg?type:"text/html"; text=page; }
            else if ("symbols.svg".equals(key))
                text=ns+"><rect id='tile' width='100%' height='100%' fill='lime'/></svg>";
            else if ("css/base.css".equals(key)) { type="text/css";text="@import 'sub/theme.css';"; }
            else if ("css/sub/theme.css".equals(key)) { type="text/css";text="@font-face{font-family:demo;src:url('../demo.ttf')}body{font-family:demo;background:url('../../bg%20img.png')}"; }
            else if ("css/demo.ttf".equals(key)) type="font/ttf";
            else if ("bg img.png".equals(key) || "a.png".equals(key)) type="image/png";
            else throw new IOException("Missing resource");
            byte[] bytes=text.getBytes(StandardCharsets.UTF_8);
            if ("font/ttf".equals(type)) bytes=java.nio.file.Files.readAllBytes(java.nio.file.Paths.get("/system/fonts/Roboto-Regular.ttf"));
            if ("image/png".equals(type)) {
                Bitmap tile=Bitmap.createBitmap(20,20,Bitmap.Config.ARGB_8888);
                tile.eraseColor(Color.GREEN);
                ByteArrayOutputStream out=new ByteArrayOutputStream();
                tile.compress(Bitmap.CompressFormat.PNG,100,out);
                bytes=out.toByteArray();
            }
            return new Response.Builder().request(new Request.Builder().url("https://fixture.invalid/").build())
                .protocol(Protocol.HTTP_1_1).code(200).message("OK").header("Content-Type",type)
                .body(ResponseBody.create(bytes,MediaType.get(type))).build();
        };
        test.runOnMainSync(()->{
            web[0]=LocalPreview.create(ui,root+"reports/page."+(svg?"svg":"html"),source);
            ui.setContentView(web[0]);
        });
        boolean[] rendered={false};
        for(int i=0;i<50 && !rendered[0];i++) {
            Thread.sleep(120);
            test.runOnMainSync(()->{
                WebView v=web[0];
                if(v.getWidth()<100 || v.getHeight()<100) return;
                Bitmap sample=Bitmap.createBitmap(1,1,Bitmap.Config.ARGB_8888);
                Canvas c=new Canvas(sample);
                c.translate(-v.getWidth()/2f,-v.getHeight()/2f);
                v.draw(c);
                rendered[0]=sample.getPixel(0,0)==Color.GREEN && seen.contains("a.png")
                    && (svg || seen.contains("css/demo.ttf")) && seen.contains(svg?"symbols.svg":"missing.png");
            });
        }
        test.runOnMainSync(()->{ ui.setContentView(new android.view.View(ui));web[0].destroy(); });
        if(!rendered[0]) throw new AssertionError((svg?"SVG":"HTML")+" requests "+seen);
    }
}
