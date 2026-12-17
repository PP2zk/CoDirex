package dev.direct.codex;

import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;
import android.util.LruCache;
import android.view.View;
import android.widget.FrameLayout;
import android.widget.ImageView;
import java.lang.ref.WeakReference;
import java.util.ArrayList;
import java.util.Base64;
import java.util.HashMap;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import org.json.JSONObject;

/** Memory only. Keep image transfers off the live chat executor. */
final class Thumbnails {
    private final Handler main=new Handler(Looper.getMainLooper());
    private final ExecutorService worker=Executors.newSingleThreadExecutor();
    private final LruCache<String,Bitmap> decoded=new LruCache<>(8<<20) {
        @Override protected int sizeOf(String k,Bitmap b) { return b.getAllocationByteCount(); }
    };
    private final LruCache<String,byte[]> encoded=new LruCache<>(16<<20) {
        @Override protected int sizeOf(String k,byte[] b) { return b.length; }
    };
    private final LruCache<String,Long> failures=new LruCache<>(64);
    private final HashMap<String,ArrayList<WeakReference<Tile>>> pending=new HashMap<>();
    private int generation;

    void clear() {
        generation++;
        pending.clear();
        failures.evictAll();
        encoded.evictAll();
        decoded.evictAll();
    }

    void close() { clear(); worker.shutdownNow(); }

    private static final class Tile extends FrameLayout {
        final Pc pc;
        final String thread,turn,item,name,key;
        final int index;
        final boolean queued,video;
        boolean compact, editor;
        Tile(Ui ui,Pc pc,String thread,String turn,String item,int index,String name,boolean queued,boolean video) {
            super(ui);
            this.pc=pc;this.thread=thread;this.turn=turn;this.item=item;this.index=index;
            this.name=name;this.queued=queued;this.video=video;
            key=(queued?"queue/":"chat/")+thread+"/"+turn+"/"+item+(video?"/video/":"/")+index;
            setContentDescription(name);
            setClipToOutline(true);
        }

        byte[] fetch(boolean large) throws Exception {
            JSONObject query=new JSONObject().put("id",thread).put(queued?"revision":"turnId",turn)
                .put("itemId",item).put("imageIndex",index);
            if (video) query.put("video",true);
            if (queued) query.put("queued",true);
            if (large) query.put("large",true);
            return Base64.getDecoder().decode(pc.post("/thumbnail",query).getString("jpeg"));
        }
    }

    static float ratio(Bitmap bitmap) {
        return Math.max(.5f,Math.min(2f,(float)bitmap.getWidth()/bitmap.getHeight()));
    }

    private static Bitmap decode(byte[] data,int edge) {
        BitmapFactory.Options opts=new BitmapFactory.Options();
        opts.inJustDecodeBounds=true;
        BitmapFactory.decodeByteArray(data,0,data.length,opts);
        if (opts.outWidth<=0 || opts.outHeight<=0 || opts.outWidth>edge || opts.outHeight>edge) return null;
        return BitmapFactory.decodeByteArray(data,0,data.length);
    }

    void add(Ui ui,android.widget.LinearLayout parent,Pc pc,String thread,String turn,String item,
             int index,String name,boolean queued,boolean video,View fallback) {
        add(ui,parent,pc,thread,turn,item,index,name,queued,video,fallback,false);
    }

    void add(Ui ui,android.widget.LinearLayout parent,Pc pc,String thread,String turn,String item,
             int index,String name,boolean queued,boolean video,View fallback,boolean compact) {
        add(ui,parent,pc,thread,turn,item,index,name,queued,video,fallback,compact,false);
    }

    void add(Ui ui,android.widget.LinearLayout parent,Pc pc,String thread,String turn,String item,
             int index,String name,boolean queued,boolean video,View fallback,boolean compact,boolean editor) {
        Tile tile=new Tile(ui,pc,thread,turn,item,index,name,queued,video);
        tile.editor=editor;
        tile.compact=compact;
        String key=tile.key;
        int side=ui.dp(editor?78:compact?84:queued?48:172);
        ui.add(parent,tile,side,side,0);
        tile.setBackground(ui.shape(Ui.FAINT,queued && !editor?9:14,Ui.LINE));
        Bitmap cached=decoded.get(key);
        if (cached!=null) {show(tile,cached);return;}
        tile.addView(fallback,-1,-1);
        tile.addOnAttachStateChangeListener(new View.OnAttachStateChangeListener() {
            public void onViewDetachedFromWindow(View view) {}
            public void onViewAttachedToWindow(View view) {
                Bitmap hit=decoded.get(key);
                if (hit!=null) { show(tile,hit); return; }
                Long last=failures.get(key);
                if (last!=null && SystemClock.elapsedRealtime()-last<30000) return;
                ArrayList<WeakReference<Tile>> targets=pending.computeIfAbsent(key,k->new ArrayList<>());
                targets.add(new WeakReference<>(tile));
                if (targets.size()>1) return;
                int session=generation;
                worker.execute(()->{
                    try {
                        byte[] jpeg=encoded.get(key);
                        byte[] data=jpeg==null?tile.fetch(false):jpeg;
                        Bitmap bitmap=decode(data,480);
                        main.post(()->complete(session,key,data,bitmap));
                    } catch(Exception ex) {
                        main.post(()->complete(session,key,null,null));
                    }
                });
            }
        });
    }

    private void complete(int session,String key,byte[] data,Bitmap bitmap) {
        if (generation!=session) return;
        ArrayList<WeakReference<Tile>> targets=pending.remove(key);
        if (bitmap==null) { failures.put(key,SystemClock.elapsedRealtime()); return; }
        encoded.put(key,data);
        decoded.put(key,bitmap);
        for (WeakReference<Tile> ref:targets) {
            Tile tile=ref.get();
            if (tile!=null && tile.isAttachedToWindow()) show(tile,bitmap);
        }
    }

    private void show(Tile tile,Bitmap bitmap) {
        Ui ui=(Ui)tile.getContext();
        float ratio=ratio(bitmap);
        int side=ui.dp(tile.editor?78:tile.compact?84:tile.queued?48:172);
        float factor=(float)Math.sqrt(ratio);
        android.view.ViewGroup.LayoutParams params=tile.getLayoutParams();
        params.width=tile.compact || tile.editor?Math.round(side*ratio):Math.round(side*factor);
        params.height=tile.compact || tile.editor?side:Math.round(side/factor);
        tile.setLayoutParams(params);
        tile.setOnClickListener(v->PhotoViewer.open(ui,tile.name,tile.video,bitmap,worker,()->decode(tile.fetch(true),2560)));
        ImageView image=new ImageView(tile.getContext());
        image.setScaleType(ImageView.ScaleType.CENTER_CROP);
        image.setImageBitmap(bitmap);
        tile.removeAllViews();
        tile.addView(image,-1,-1);
        if (tile.video) PhotoViewer.videoBadge(ui,tile,tile.queued || tile.editor);
    }
}
