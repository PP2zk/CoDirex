package dev.direct.codex;

import android.graphics.Color;
import android.media.*;
import android.view.*;
import android.widget.*;
import java.io.IOException;
import java.util.Locale;

import static dev.direct.codex.Ui.*;

/** Let Android decode and seek directly on the authenticated desktop file. */
final class FilePlayback {
    private final FileViewer viewer;
    private final Ui ui;
    private final boolean video;
    private final FrameLayout stage;
    private final SurfaceView screen;
    private final TextView play,time;
    private final SeekBar seek;
    private final ProgressBar loading;
    private MediaPlayer player;
    private volatile MediaDataSource input;
    private volatile boolean released;
    private boolean ready,dragging,surfaceReady;
    private int width,height;
    private final Runnable tick=new Runnable() {
        @Override public void run() {
            if (released || !ready) return;
            if (!dragging) seek.setProgress(player.getCurrentPosition());
            seek.postDelayed(this,400);
        }
    };

    FilePlayback(FileViewer viewer,boolean video) {
        this.viewer=viewer;
        this.video=video;
        ui=viewer.ui;
        stage=ui.flex(viewer.body,new FrameLayout(ui));
        stage.setBackgroundColor(video?Color.BLACK:BG);
        screen=new SurfaceView(ui);
        if (video) {
            stage.addView(screen,new FrameLayout.LayoutParams(FULL,FULL,Gravity.CENTER));
            stage.addOnLayoutChangeListener((v,l,t,r,b,ol,ot,or,ob)->resize());
            screen.getHolder().addCallback(new SurfaceHolder.Callback() {
                public void surfaceCreated(SurfaceHolder holder) {
                    surfaceReady=true;
                    if (!released && player!=null) player.setDisplay(holder);
                }
                public void surfaceChanged(SurfaceHolder holder,int format,int w,int h) {}
                public void surfaceDestroyed(SurfaceHolder holder) {
                    surfaceReady=false;
                    if (!released && player!=null) {
                        pause();
                        player.setDisplay(null);
                    }
                }
            });
        } else {
            TextView note=ui.label("♫",90,GREEN,true);
            note.setGravity(Gravity.CENTER);
            note.setBackground(ui.shape(PALE,32,0));
            stage.addView(note,new FrameLayout.LayoutParams(ui.dp(168),ui.dp(168),Gravity.CENTER));
        }
        loading=new ProgressBar(ui);
        stage.addView(loading,new FrameLayout.LayoutParams(ui.dp(42),ui.dp(42),Gravity.CENTER));
        LinearLayout bar=ui.fill(viewer.body,ui.box(false));
        ui.padding(bar,12,8);
        seek=ui.fill(bar,new SeekBar(ui));
        seek.setContentDescription("Playback position");
        seek.setMinimumHeight(ui.dp(42));
        seek.setEnabled(false);
        LinearLayout row=ui.fill(bar,ui.box(true));
        play=ui.add(row,ui.button("Play",GREEN,WHITE,this::toggle),ui.dp(88),WRAP,0);
        ui.enabled(play,false);
        time=ui.flex(row,ui.single("Loading…",13,MUTED,false));
        time.setGravity(Gravity.CENTER);
        if (video) {
            TextView full=ui.button("⛶",FAINT,TEXT,()->{
                boolean enter=viewer.toolbar.getVisibility()==View.VISIBLE;
                viewer.toolbar.setVisibility(enter?View.GONE:View.VISIBLE);
                bar.setVisibility(enter?View.GONE:View.VISIBLE);
                viewer.dialog.getWindow().getDecorView().setSystemUiVisibility(enter?
                    View.SYSTEM_UI_FLAG_FULLSCREEN|View.SYSTEM_UI_FLAG_HIDE_NAVIGATION|View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY:0);
            });
            full.setContentDescription("Fullscreen");
            full.setTextSize(19);
            ui.add(row,full,ui.dp(50),ui.dp(50),0);
            stage.setOnClickListener(v->full.performClick());
        }
        seek.setOnSeekBarChangeListener(new SeekBar.OnSeekBarChangeListener() {
            public void onProgressChanged(SeekBar bar,int progress,boolean user) {
                time.setText(format(progress)+" / "+format(bar.getMax()));
                if (user && !dragging) jump();
            }
            public void onStartTrackingTouch(SeekBar bar) {dragging=true;}
            public void onStopTrackingTouch(SeekBar bar) {dragging=false;jump();}
        });
        stage.getViewTreeObserver().addOnWindowFocusChangeListener(focused->{if (!focused) pause();});
    }

    void load() {
        viewer.network.execute(()->{
            MediaPlayer p=new MediaPlayer();
            try {
                input=viewer.file.media();
                if (released) {closeInput(); p.release();return;}
                p.setDataSource(input);
            } catch(Exception e) {
                p.release();
                viewer.update(()->viewer.failed("Could not load media from this computer."));
                return;
            }
            ui.runOnUiThread(()->{
                if (released || !viewer.dialog.isShowing()) {p.release();return;}
                player=p;
                p.setOnErrorListener((mp,what,extra)->{
                    if (!released) viewer.failed("Playback failed. Check the connection or try another app.");
                    return true;
                });
                p.setOnInfoListener((mp,what,extra)->{
                    if (released) return false;
                    if (what==MediaPlayer.MEDIA_INFO_BUFFERING_START) loading.setVisibility(View.VISIBLE);
                    if (what==MediaPlayer.MEDIA_INFO_VIDEO_RENDERING_START || what==MediaPlayer.MEDIA_INFO_BUFFERING_END)
                        loading.setVisibility(View.GONE);
                    return false;
                });
                p.setOnPreparedListener(mp->{
                    if (released) return;
                    ready=true;
                    if (!video || !stage.hasWindowFocus()) loading.setVisibility(View.GONE);
                    int duration=Math.max(0,p.getDuration());
                    seek.setMax(duration);
                    seek.setEnabled(duration>0);
                    time.setText("0:00 / "+format(duration));
                    ui.enabled(play,true);
                    if (stage.hasWindowFocus()) toggle();
                    seek.post(tick);
                });
                p.setOnCompletionListener(mp->{
                    if (!released) {play.setText("Play");stage.setKeepScreenOn(false);}
                });
                p.setOnVideoSizeChangedListener((mp,w,h)->{width=w;height=h;resize();});
                try {
                    if (surfaceReady) p.setDisplay(screen.getHolder());
                    p.prepareAsync();
                } catch (RuntimeException error) {
                    viewer.failed("Could not start playback. Try another app.");
                }
            });
        });
    }

    private void resize() {
        int w=stage.getWidth(),h=stage.getHeight();
        if (width<=0 || height<=0 || w<=0 || h<=0 || released) return;
        float fit=Math.min((float)w/width,(float)h/height);
        screen.setLayoutParams(new FrameLayout.LayoutParams(Math.round(width*fit),Math.round(height*fit),Gravity.CENTER));
    }

    private static String format(int ms) {
        return String.format(Locale.ROOT,"%d:%02d",ms/60000,(ms/1000)%60);
    }
    private void jump() {
        if (ready && !released) player.seekTo(seek.getProgress(),MediaPlayer.SEEK_CLOSEST);
    }
    private void pause() {
        if (!released && ready && player.isPlaying()) {
            player.pause(); play.setText("Play"); stage.setKeepScreenOn(false);
        }
    }
    private void toggle() {
        if (!ready || released) return;
        if (player.isPlaying()) pause();
        else {player.start(); play.setText("Pause"); stage.setKeepScreenOn(true);}
    }
    private void closeInput() {
        try {if (input!=null) input.close();} catch(IOException ignored) {}
    }
    void release() {
        released=true;
        seek.removeCallbacks(tick);
        stage.setKeepScreenOn(false);
        // Closing a MediaDataSource may wait for a pending network read.
        MediaPlayer previous=player;
        player=null;
        java.util.concurrent.CompletableFuture.runAsync(()->{
            closeInput();
            if (previous!=null) previous.release();
        });
    }
}
