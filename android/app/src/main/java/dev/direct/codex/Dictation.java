package dev.direct.codex;

import android.graphics.*;
import android.view.*;
import android.widget.LinearLayout;
import android.widget.TextView;
import android.media.*;
import android.os.Handler;
import android.os.Looper;
import android.widget.EditText;
import java.util.Arrays;
import java.util.Base64;
import java.util.Locale;
import java.util.concurrent.Callable;
import java.util.concurrent.Executor;
import java.util.function.BooleanSupplier;
import org.json.*;

/** One recording scoped to the originating chat, PC and foreground lifetime. */
final class Dictation {
    private final Ui ui;
    private final boolean chatgpt;
    private final Handler main=new Handler(Looper.getMainLooper());
    private final BooleanSupplier valid;
    private final EditText draft;
    private final LinearLayout composer,bar;
    private final View stop,arrow;
    private final TextView status,retry;
    private final Executor executor;
    private Callable<String> pending;
    private final Runnable retryOnce=()->attempt(false);
    private final Wave wave;
    private final Runnable send;
    private final String original;
    private boolean sendRequested;
    private volatile boolean cancelled, stopped;

    Dictation(Ui ui, Executor executor, Pc host, String chat, EditText draft, BooleanSupplier valid,
              LinearLayout composer, Runnable send) {
        this.ui=ui;
        this.executor=executor;
        chatgpt=Boolean.TRUE.equals(new Vault(ui).chatGPTDictation(host));
        this.valid=valid;
        this.draft=draft;
        this.send=send;
        this.original=draft.getText().toString();
        this.composer=composer;
        LinearLayout parent=(LinearLayout)composer.getParent();
        bar=ui.fill(parent,ui.box(true));
        bar.setBackground(ui.shape(Ui.WHITE,28,Ui.LINE));
        ui.padding(bar,8,8);
        // Keep the focused field attached and the keyboard in place during recording.
        composer.getLayoutParams().height=0;
        composer.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS);
        int size=ui.dp(40);
        TextView close=ui.add(bar,ui.label("×",26,Ui.TEXT,false),size,size,0);
        close.setGravity(Gravity.CENTER);
        close.setContentDescription("Cancel dictation");
        ui.clickable(close,Ui.FAINT,20,this::cancel);
        ui.gap(bar,8);
        wave=ui.add(bar,new Wave(ui),0,size,1);
        wave.setContentDescription("Recording up to 60 seconds. Stop to insert text.");
        status=ui.flex(bar,ui.label(chatgpt?"Transcribing with ChatGPT…":"Transcribing on your computer…",14,Ui.MUTED,false));
        status.setVisibility(View.GONE);
        ui.gap(bar,8);
        stop=ui.add(bar,ui.icon("turn","Stop and insert text",Ui.TEXT,null),size,size,0);
        ui.clickable(stop,Ui.FAINT,20,()->stop(false));
        arrow=ui.icon("send","Transcribe and send",Ui.WHITE,null);
        if(send!=null) {
            ui.gap(bar,8);
            ui.add(bar,arrow,size,size,0);
            ui.clickable(arrow,Ui.GREEN,20,()->stop(true));
        }
        retry=ui.add(bar,ui.label("Retry",14,Ui.WHITE,true),Ui.WRAP,size,0);
        ui.padding(retry,14,0);
        retry.setGravity(Gravity.CENTER);
        ui.clickable(retry,Ui.GREEN,20,()->{
            if(pending==null || cancelled || retry.getVisibility()!=View.VISIBLE) return;
            if(!valid.getAsBoolean()) { status.setText("Reconnect before retrying.");return; }
            // A manual retry always returns text for review.
            sendRequested=false;
            attempt(true);
        });
        retry.setVisibility(View.GONE);
        executor.execute(()->{
            try {
                byte[] data=record();
                if(cancelled) return;
                main.post(()->{
                    if(cancelled) return;
                    stop(false);
                    if(data.length<6400){finish(null,"Recording too short.");return;}
                    transcribe(()->host.post(chatgpt?"/dictate/chatgpt":"/dictate",payload(chat,data)).getString("text"));
                });
            } catch(Exception e) { finish(null,"Could not record. Check microphone access and try again."); }
        });
    }

    boolean active() { return !cancelled; }

    private void stop(boolean submit) {
        if(stopped || cancelled) return;
        sendRequested=submit;
        stopped=true;
        wave.setVisibility(View.GONE);
        stop.setVisibility(View.GONE);
        arrow.setVisibility(View.GONE);
        status.setVisibility(View.VISIBLE);
    }

    static float level(byte[] pcm,int start,int bytes) {
        double sum=0;
        for(int i=start;i+1<start+bytes;i+=2) {
            int sample=(pcm[i]&255) | (pcm[i+1]<<8);
            sum+=sample*sample;
        }
        double rms=Math.sqrt(sum/Math.max(1,bytes/2));
        return (float)Math.min(1,Math.log1p(rms/150)/4);
    }

    private static final class Wave extends View {
        final Paint paint=new Paint(Paint.ANTI_ALIAS_FLAG);
        final float[] samples=new float[96];
        final int pitch;
        int next;
        Wave(Ui ui) {
            super(ui);
            pitch=ui.dp(6);
            paint.setColor(Ui.MUTED);
            paint.setStrokeWidth(ui.dp(3));
            paint.setStrokeCap(Paint.Cap.ROUND);
        }
        void push(float value) {
            samples[next]=value;
            next=(next+1)%samples.length;
            invalidate();
        }
        @Override protected void onDraw(Canvas canvas) {
            float mid=getHeight()/2f;
            for(int i=0,x=getWidth()-pitch/2;x>0 && i<samples.length;i++,x-=pitch) {
                float sample=samples[(next+samples.length-i-1)%samples.length];
                float h=sample*mid*.78f;
                paint.setAlpha(80+(int)(175*Math.min(1,sample*4)));
                canvas.drawLine(x,mid-h,x,mid+h+.5f,paint);
            }
        }
    }

    private byte[] record() throws Exception {
        int channel=AudioFormat.CHANNEL_IN_MONO, encoding=AudioFormat.ENCODING_PCM_16BIT;
        int buffer=Math.max(8192,AudioRecord.getMinBufferSize(16000,channel,encoding));
        AudioRecord recorder=new AudioRecord(MediaRecorder.AudioSource.MIC,16000,channel,encoding,buffer);
        byte[] data=new byte[16000*2*60];
        int used=0;
        try {
            if(cancelled) return new byte[0];
            recorder.startRecording();
            if(recorder.getRecordingState()!=AudioRecord.RECORDSTATE_RECORDING) throw new IllegalStateException();
            while (!cancelled && !stopped && used<data.length) {
                int n=recorder.read(data,used,Math.min(1600,data.length-used));
                if(n<=0) throw new IllegalStateException();
                float sample=level(data,used,n);
                main.post(()->{if(!cancelled && !stopped) wave.push(sample);});
                used+=n;
            }
        } finally { recorder.release(); }
        return Arrays.copyOf(data,used);
    }

    static JSONObject payload(String chat,byte[] data) throws JSONException {
        JSONObject file=new JSONObject().put("name","voice.pcm").put("data",Base64.getEncoder().encodeToString(data));
        return new JSONObject().put("id",chat).put("text",Locale.getDefault().toLanguageTag())
            .put("files",new JSONArray().put(file));
    }

    void transcribe(Callable<String> operation) {
        if(cancelled) return;
        pending=operation;
        attempt(true);
    }

    private void attempt(boolean allowRetry) {
        if(cancelled || pending==null) return;
        if(!valid.getAsBoolean()) { failed("Reconnect before retrying.");return; }
        retry.setVisibility(View.GONE);
        status.setTextColor(Ui.MUTED);
        status.setText(chatgpt?"Transcribing with ChatGPT…":"Transcribing on your computer…");
        Callable<String> operation=pending;
        executor.execute(()->{
            if(cancelled) return;
            try {
                String text=operation.call();
                if(text==null || text.trim().isEmpty()) main.post(()->failed("No speech recognized."));
                else finish(text,null);
            } catch(Exception e) {
                main.post(()->{
                    if(cancelled) return;
                    if(e instanceof Pc.Failure) failed(e.getMessage());
                    else if(e instanceof javax.net.ssl.SSLException) failed("Secure connection failed. Check pairing.");
                    else if(e instanceof java.io.IOException) {
                        if(allowRetry) {
                            status.setText("Connection interrupted. Retrying…");
                            main.postDelayed(retryOnce,1000);
                        } else failed(e instanceof java.net.SocketTimeoutException
                                ?"Computer connection timed out.":"Could not reach the computer.");
                    } else failed("Unexpected transcription response.");
                });
            }
        });
    }

    private void failed(String message) {
        if(cancelled) return;
        status.setTextColor(Ui.RED);
        status.setText(message);
        retry.setVisibility(View.VISIBLE);
    }

    void cancel() {
        if(cancelled) return;
        cancelled=true;
        main.removeCallbacks(retryOnce);
        pending=null;
        composer.getLayoutParams().height=Ui.WRAP;
        composer.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_AUTO);
        ((LinearLayout)bar.getParent()).removeView(bar);
        composer.requestLayout();
    }

    private void finish(String text,String error) {
        main.post(()->{
            if(cancelled) return;
            cancel();
            if(!valid.getAsBoolean()) {ui.toast("Chat changed or disconnected. Draft unchanged.");return;}
            if(error!=null) {ui.toast(error);return;}
            if(text!=null && !text.trim().isEmpty()) {
                boolean unchanged=original.contentEquals(draft.getText());
                if (draft.length()>0 && !Character.isWhitespace(draft.getText().charAt(draft.length()-1))) draft.append(" ");
                draft.append(text);
                draft.setSelection(draft.length());
                if(sendRequested && unchanged && send!=null) send.run();
            }
        });
    }
}
