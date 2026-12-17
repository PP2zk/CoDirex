package dev.direct.codex;

import android.app.Instrumentation;
import android.content.Intent;
import android.view.View;
import android.widget.EditText;
import java.lang.reflect.*;
import java.util.*;
import java.util.concurrent.FutureTask;
import org.json.JSONObject;

// No system prompts, physical microphone access or network traffic. Exercise
// the real permission callback and inject only the completed PC transcript.
final class MicCheck {
    private static Field field(Object instance,String name) throws Exception {
        Field result=instance.getClass().getDeclaredField(name);
        result.setAccessible(true);
        return result;
    }

    static void run(Instrumentation test,boolean preview) throws Exception {
        MainActivity ui=(MainActivity)test.startActivitySync(new Intent(test.getTargetContext(),MainActivity.class)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
        try {
            int[] guarded={0};
            FutureTask<EditText> exercise=new FutureTask<>(()->{
                Pc pc=new Pc("127.0.0.1:8731","fixture",new byte[]{1,2,3});
                field(ui,"pc").set(ui,pc);
                Class<?> type=Class.forName(MainActivity.class.getName()+"$Chat");
                Constructor<?> ctor=type.getDeclaredConstructor(MainActivity.class,JSONObject.class);
                ctor.setAccessible(true);
                Object chat=ctor.newInstance(ui,new JSONObject().put("id","chat").put("title","Fixture"));
                field(ui,"current").set(ui,chat);
                EditText draft=(EditText)field(chat,"draft").get(chat);
                draft.setText("Typed");
                Method buttons=type.getDeclaredMethod("buttons");
                buttons.setAccessible(true);
                buttons.invoke(chat);
                View mic=(View)field(chat,"mic").get(chat);
                if(mic.isEnabled()) throw new AssertionError("Offline microphone enabled");
                field(chat,"online").setBoolean(chat,true);
                buttons.invoke(chat);
                if(!mic.isEnabled()) throw new AssertionError("Online microphone disabled");
                field(ui,"microphoneRequest").set(ui,chat);
                ui.onRequestPermissionsResult(43,new String[]{android.Manifest.permission.RECORD_AUDIO},new int[]{-1});
                if(field(ui,"microphoneRequest").get(ui)!=null || field(ui,"dictation").get(ui)!=null ||
                    !"Typed".contentEquals(draft.getText())) throw new AssertionError("Permission denial changed draft");
                byte[] pcm=new byte[32000];
                new Random(17).nextBytes(pcm);
                if(Dictation.level(pcm,0,1600)<=0 || Dictation.level(new byte[1600],0,1600)!=0)
                    throw new AssertionError("Microphone waveform ignored PCM");
                JSONObject payload=Dictation.payload("chat",pcm);
                String data=payload.getJSONArray("files").getJSONObject(0).getString("data");
                if(!"chat".equals(payload.getString("id")) || !Arrays.equals(pcm,Base64.getDecoder().decode(data)))
                    throw new AssertionError("Audio payload changed");
                Method finish=Dictation.class.getDeclaredMethod("finish",String.class,String.class);
                finish.setAccessible(true);
                android.widget.LinearLayout composer=(android.widget.LinearLayout)field(chat,"composer").get(chat);
                for(int k=0;k<4;k++) {
                    boolean valid=k!=1;
                    Dictation request=new Dictation(ui,unused->{},pc,"chat",draft,()->valid,composer,()->guarded[0]++);
                    if(!request.active() || composer.getLayoutParams().height!=0)
                        throw new AssertionError("No inline recording bar");
                    ((View)field(request,k==2?"stop":"arrow").get(request)).performClick();
                    if(k==0) request.cancel();
                    finish.invoke(request,k==2?"Ready":k==3?"More":"Ignored",null);
                }
                return draft;
            });
            test.runOnMainSync(exercise);
            EditText draft=exercise.get();
            for(String state:new String[]{"idle","active","resume"}) {
                FutureTask<Void> layout=new FutureTask<>(()->{
                    Object chat=field(ui,"current").get(ui);
                    Field body=Class.forName(MainActivity.class.getName()+"$Screen").getDeclaredField("body");
                    body.setAccessible(true);
                    View page=(View)body.get(chat);
                    if(page.getParent()==null) {
                        android.widget.LinearLayout root=ui.root;
                        root.removeAllViews();
                        ui.flex(root,page);
                    }
                    field(chat,"turn").set(chat,state.equals("active")?"turn":"");
                    field(chat,"mode").set(chat,"idle");
                    field(chat,"resumable").set(chat,state.equals("resume")?"turn":"");
                    Method buttons=chat.getClass().getDeclaredMethod("buttons");
                    buttons.setAccessible(true);
                    buttons.invoke(chat);
                    for(String key:new String[]{"send","turnButton","queue","steer"}) {
                        View button=(View)field(chat,key).get(chat);
                        android.view.ViewGroup.MarginLayoutParams lp=(android.view.ViewGroup.MarginLayoutParams)button.getLayoutParams();
                        if(lp.rightMargin!=ui.dp(4) || lp.bottomMargin!=ui.dp(4) ||
                            (button instanceof android.widget.TextView ? ((android.widget.TextView)button).getMinHeight() : lp.height)!=ui.dp(40))
                            throw new AssertionError(key+" unexpected touch bounds");
                    }
                    return null;
                });
                test.runOnMainSync(layout);
                layout.get();
                test.waitForIdleSync();
                if(preview) Thread.sleep(2000);
            }
            FutureTask<String> read=new FutureTask<>(()->draft.getText().toString());
            test.runOnMainSync(read);
            if(!"Typed Ready More".equals(read.get()) || guarded[0]!=0)
                throw new AssertionError("Late, cancelled or changed draft submitted");
            int[] sent={0};
            java.util.concurrent.atomic.AtomicInteger calls=new java.util.concurrent.atomic.AtomicInteger();
            FutureTask<Dictation> failure=new FutureTask<>(()->{
                Object chat=field(ui,"current").get(ui);
                android.widget.LinearLayout composer=(android.widget.LinearLayout)field(chat,"composer").get(chat);
                // Skip the microphone task and run only synthetic uploads.
                java.util.concurrent.Executor fake=new java.util.concurrent.Executor(){
                    boolean first=true;
                    public void execute(Runnable r){if(first) first=false; else r.run();}
                };
                Dictation d=new Dictation(ui,fake,(Pc)field(ui,"pc").get(ui),"chat",draft,()->true,composer,()->sent[0]++);
                ((View)field(d,"arrow").get(d)).performClick();
                d.transcribe(()->{
                    int n=calls.incrementAndGet();
                    if(n<=2) throw new java.net.SocketException();
                    if(n==3) throw new Pc.Failure("Sign in to ChatGPT on your computer.");
                    return "Recovered";
                });
                return d;
            });
            test.runOnMainSync(failure);
            Dictation failed=failure.get();
            View retry=(View)field(failed,"retry").get(failed);
            Thread.sleep(1300);
            test.waitForIdleSync();
            if(calls.get()!=2 || retry.getVisibility()!=View.VISIBLE) throw new AssertionError("Network retry limit");
            test.runOnMainSync(retry::performClick);
            test.waitForIdleSync();
            if(preview) Thread.sleep(1800);
            if(calls.get()!=3 || retry.getVisibility()!=View.VISIBLE) throw new AssertionError("Server error retried");
            test.runOnMainSync(()->{retry.performClick();retry.performClick();});
            test.waitForIdleSync();
            if(calls.get()!=4 || sent[0]!=0 || failed.active() || field(failed,"pending").get(failed)!=null ||
                    !"Typed Ready More Recovered".contentEquals(draft.getText())) throw new AssertionError("Retry must insert once");
            FutureTask<Dictation> direct=new FutureTask<>(()->{
                Object chat=field(ui,"current").get(ui);
                android.widget.LinearLayout composer=(android.widget.LinearLayout)field(chat,"composer").get(chat);
                Dictation request=new Dictation(ui,unused->{},(Pc)field(ui,"pc").get(ui),"chat",draft,()->true,composer,()->sent[0]++);
                Object wave=field(request,"wave").get(request);
                Method push=wave.getClass().getDeclaredMethod("push",float.class);
                push.setAccessible(true);
                for(int i=0;i<32;i++) push.invoke(wave,Math.max(0f,(float)Math.sin(i*.32f))*.85f);
                return request;
            });
            test.runOnMainSync(direct);
            Dictation request=direct.get();
            test.waitForIdleSync();
            if(preview) Thread.sleep(2000);
            FutureTask<Void> confirm=new FutureTask<>(()->{
                ((View)field(request,"arrow").get(request)).performClick();
                Method finish=Dictation.class.getDeclaredMethod("finish",String.class,String.class);
                finish.setAccessible(true);
                finish.invoke(request,"Send",null);
                return null;
            });
            test.runOnMainSync(confirm);
            confirm.get();
            test.waitForIdleSync();
            if(sent[0]!=1) throw new AssertionError("Direct send was not invoked once");
        } finally {test.runOnMainSync(ui::finish);}
    }
}
