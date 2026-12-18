package dev.direct.codex;

import android.app.Dialog;
import android.graphics.*;
import android.graphics.drawable.*;
import java.io.*;
import java.nio.ByteBuffer;
import android.view.*;
import android.widget.*;
import java.util.concurrent.Callable;
import java.util.concurrent.Executor;

/** The preview always starts fitted to the full frame. Zoom is relative to fit. */
final class PhotoViewer extends View {
    private Bitmap bitmap;
    private Drawable drawable;
    private final Paint paint=new Paint(Paint.FILTER_BITMAP_FLAG);
    private final ScaleGestureDetector pinch;
    private final GestureDetector gestures;
    private float zoom=1, dx, dy;
    private volatile boolean closed;

    static void videoBadge(Ui ui,FrameLayout parent,boolean small) {
        TextView badge=ui.label("Video",small?8:11,Color.WHITE,true);
        badge.setBackground(ui.shape(0xcc172421,5,0));
        ui.padding(badge,small?2:5,2);
        FrameLayout.LayoutParams pos=new FrameLayout.LayoutParams(-2,-2,Gravity.BOTTOM|Gravity.RIGHT);
        pos.rightMargin=pos.bottomMargin=ui.dp(small?3:8);
        parent.addView(badge,pos);
    }

    static void open(Ui ui,String name,boolean video,Bitmap initial,Executor executor,Callable<Bitmap> load) {
        Dialog dialog=new Dialog(ui,android.R.style.Theme_Material_NoActionBar);
        FrameLayout root=new FrameLayout(ui);
        root.setBackgroundColor(Color.BLACK);
        PhotoViewer viewer=new PhotoViewer(ui);
        viewer.bitmap=initial;
        viewer.setContentDescription(name);
        root.addView(viewer,-1,-1);
        if (video) videoBadge(ui,root,false);
        ProgressBar loading=new ProgressBar(ui);
        root.addView(loading,new FrameLayout.LayoutParams(ui.dp(36),ui.dp(36),Gravity.CENTER));
        loading.setVisibility(initial==null?VISIBLE:GONE);
        TextView close=ui.label("×",30,Color.WHITE,false);
        close.setContentDescription(video?"Close video preview":"Close image");
        close.setGravity(Gravity.CENTER);
        ui.clickable(close,0x99000000,24,dialog::dismiss);
        FrameLayout.LayoutParams pos=new FrameLayout.LayoutParams(ui.dp(48),ui.dp(48),Gravity.TOP|Gravity.END);
        pos.setMargins(ui.dp(10),ui.dp(10),ui.dp(10),ui.dp(10));
        root.addView(close,pos);
        root.setOnApplyWindowInsetsListener((v,insets)->{
            v.setPadding(insets.getSystemWindowInsetLeft(),insets.getSystemWindowInsetTop(),
                insets.getSystemWindowInsetRight(),insets.getSystemWindowInsetBottom());
            return insets;
        });
        // Keep the underlying editor connected to the IME while the preview covers it.
        dialog.getWindow().addFlags(WindowManager.LayoutParams.FLAG_ALT_FOCUSABLE_IM);
        dialog.setContentView(root);
        dialog.setOnDismissListener(d->{viewer.closed=true;viewer.bitmap=null;});
        dialog.show();
        executor.execute(()->{
            if (viewer.closed) return;
            Bitmap result=null;
            try { result=load.call(); } catch(Exception ignored) {}
            Bitmap full=result;
            ui.runOnUiThread(()->{
                if (!dialog.isShowing() || ui.isDestroyed()) return;
                loading.setVisibility(GONE);
                if (full!=null) { viewer.bitmap=full; viewer.invalidate(); }
                else {
                    if (initial==null) dialog.dismiss();
                    Toast.makeText(ui,initial==null?"Image unavailable":"Only the preview is available",Toast.LENGTH_SHORT).show();
                }
            });
        });
    }

    PhotoViewer(Ui ui) {
        super(ui);
        pinch=new ScaleGestureDetector(ui,new ScaleGestureDetector.SimpleOnScaleGestureListener(){
            @Override public boolean onScale(ScaleGestureDetector d) {
                scale(zoom*d.getScaleFactor(),d.getFocusX(),d.getFocusY());
                return true;
            }
        });
        pinch.setQuickScaleEnabled(false);
        gestures=new GestureDetector(ui,new GestureDetector.SimpleOnGestureListener(){
            @Override public boolean onDown(MotionEvent e){return true;}
            @Override public boolean onDoubleTap(MotionEvent e){
                scale(zoom>1.01f?1:3,e.getX(),e.getY());return true;
            }
            @Override public boolean onScroll(MotionEvent a,MotionEvent b,float x,float y){
                if (!pinch.isInProgress()) {dx-=x;dy-=y;invalidate();}
                return true;
            }
        });
    }

    void load(FileViewer viewer,FrameLayout stage) {
        if (viewer.file.size<=0 || viewer.file.size>32L*1024*1024) {
            viewer.failed("Image is empty or exceeds the 32 MB preview limit.");
            return;
        }
        ProgressBar loading=new ProgressBar(viewer.ui);
        stage.addView(loading,new FrameLayout.LayoutParams(viewer.ui.dp(40),viewer.ui.dp(40),Gravity.CENTER));
        viewer.network.execute(()->{
            try (DataInputStream in=new DataInputStream(viewer.file.open())) {
                byte[] bytes=new byte[(int)viewer.file.size];
                in.readFully(bytes);
                if (closed) return;
                Drawable image;
                if (android.os.Build.VERSION.SDK_INT>=28) {
                    image=ImageDecoder.decodeDrawable(ImageDecoder.createSource(ByteBuffer.wrap(bytes)),
                        (decoder,info,src)->{
                            int edge=Math.max(info.getSize().getWidth(),info.getSize().getHeight());
                            if (edge>2048) decoder.setTargetSampleSize(1+(edge-1)/2048);
                        });
                } else {
                    BitmapFactory.Options opts=new BitmapFactory.Options();
                    opts.inJustDecodeBounds=true;
                    BitmapFactory.decodeByteArray(bytes,0,bytes.length,opts);
                    opts.inJustDecodeBounds=false;
                    opts.inSampleSize=1;
                    while (Math.max(opts.outHeight,opts.outWidth)/opts.inSampleSize>2048) opts.inSampleSize*=2;
                    Bitmap frame=BitmapFactory.decodeByteArray(bytes,0,bytes.length,opts);
                    if (frame==null) throw new IOException();
                    image=new BitmapDrawable(getResources(),frame);
                }
                viewer.update(()->{
                    stage.removeView(loading);
                    drawable=image;
                    image.setCallback(this);
                    if (image instanceof Animatable animation) animation.start();
                    invalidate();
                });
            } catch (IOException | RuntimeException e) {
                viewer.update(()->viewer.failed("Could not decode this image. Try another app."));
            }
        });
    }

    void clear() {
        closed=true;
        if (drawable instanceof Animatable animation) animation.stop();
        if (drawable!=null) drawable.setCallback(null);
        drawable=null;
    }

    @Override protected boolean verifyDrawable(Drawable d) {
        return d==drawable || super.verifyDrawable(d);
    }

    private void scale(float value,float x,float y) {
        float next=Math.max(1,Math.min(10,value)), r=next/zoom;
        dx=dx*r+(x-getWidth()/2f)*(1-r);
        dy=dy*r+(y-getHeight()/2f)*(1-r);
        zoom=next;
        invalidate();
    }

    @Override public boolean onTouchEvent(MotionEvent e) {
        pinch.onTouchEvent(e);
        gestures.onTouchEvent(e);
        return true;
    }

    @Override protected void onDraw(Canvas canvas) {
        if (bitmap==null && drawable==null) return;
        float width=bitmap!=null?bitmap.getWidth():drawable.getIntrinsicWidth();
        float height=bitmap!=null?bitmap.getHeight():drawable.getIntrinsicHeight();
        float fit=Math.min(getWidth()/width,getHeight()/height);
        float w=width*fit*zoom,h=height*fit*zoom;
        float x=Math.max(0,(w-getWidth())/2),y=Math.max(0,(h-getHeight())/2);
        dx=Math.max(-x,Math.min(x,dx)); dy=Math.max(-y,Math.min(y,dy));
        float left=(getWidth()-w)/2+dx,top=(getHeight()-h)/2+dy;
        if (drawable==null) canvas.drawBitmap(bitmap,null,new RectF(left,top,left+w,top+h),paint);
        else {
            drawable.setBounds(Math.round(left),Math.round(top),Math.round(left+w),Math.round(top+h));
            drawable.draw(canvas);
        }
    }
}
