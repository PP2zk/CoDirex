package dev.direct.codex;

import android.app.Instrumentation;
import android.content.*;
import android.os.SystemClock;
import android.view.*;
import android.widget.*;
import java.util.Base64;
import java.util.concurrent.FutureTask;
import java.util.function.BooleanSupplier;

// Only on a disposable emulator with Wi-Fi and mobile data. The host runs checks/handoff.go.
final class HandoffCheck {
    private static void await(Instrumentation test,BooleanSupplier predicate,String step) throws Exception {
        for(int i=0;i<100;i++){
            FutureTask<Boolean> ok=new FutureTask<>(predicate::getAsBoolean);
            test.runOnMainSync(ok);
            if(ok.get()) return;
            Thread.sleep(100);
        }
        throw new AssertionError(step);
    }
    private static TextView find(View view,String text) {
        if(view instanceof TextView t && text.contentEquals(t.getText())) return t;
        if(view instanceof ViewGroup g) for(int i=0;i<g.getChildCount();i++){
            TextView child=find(g.getChildAt(i),text);
            if(child!=null) return child;
        }
        return null;
    }
    private static View action(View view,String description) {
        if(description.equals(view.getContentDescription())) return view;
        if(view instanceof ViewGroup group) for(int i=0;i<group.getChildCount();i++){
            View child=action(group.getChildAt(i),description);
            if(child!=null) return child;
        }
        return null;
    }
    private static EditText draft(View view) {
        if(view instanceof EditText input && input.isShown()) return input;
        if(view instanceof ViewGroup group) for(int i=0;i<group.getChildCount();i++){
            EditText input=draft(group.getChildAt(i));
            if(input!=null) return input;
        }
        return null;
    }
    private static void pull(Instrumentation test,MainActivity ui) throws Exception {
        test.runOnMainSync(()->{
            long now=SystemClock.uptimeMillis();
            for(int i=0;i<=6;i++){
                MotionEvent event=MotionEvent.obtain(now,now+16*i,i==0?0:i==6?1:2,ui.root.getWidth()/2f,ui.dp(235+20*i),0);
                ui.root.dispatchTouchEvent(event);
                event.recycle();
            }
        });
        Thread.sleep(650);
    }
    private static void respond(Instrumentation test,int button) throws Exception {
        await(test,()->{
            for(View root:android.view.inspector.WindowInspector.getGlobalWindowViews()) {
                if(find(root,"Use one banked reset?")!=null) {
                    root.findViewById(button).performClick();
                    return true;
                }
            }
            return false;
        },"reset confirmation");
    }
    // Run with checks/send.go. Exercise rejection, uncertainty, early echo
    // and an idle snapshot that stays stale until a read-only refresh.
    static void send(Instrumentation test,String fixture) throws Exception {
        Context app=test.getTargetContext();
        Vault vault=new Vault(app);
        if (!"ranchu".equals(android.os.Build.HARDWARE) || vault.load()!=null)
            throw new AssertionError("Use an empty emulator");
        String[] parts=fixture.split(":",2);
        Pc pc=new Pc("10.0.2.2:"+parts[0],"fixture",Base64.getDecoder().decode(parts[1]));
        vault.save(pc);
        MainActivity ui=(MainActivity)test.startActivitySync(new Intent(app,MainActivity.class).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
        try {
            for (String label:new String[]{"rejected","uncertain","early","delayed"}) {
                String id=switch(label) {
                    case "early" -> "11111111-1111-4111-8111-111111111111";
                    case "delayed" -> "22222222-2222-4222-8222-222222222222";
                    case "rejected" -> "33333333-3333-4333-8333-333333333333";
                    default -> "44444444-4444-4444-8444-444444444444";
                };
                test.runOnMainSync(()->ui.route(new Intent().putExtra("computer",Alerts.key(pc)).putExtra("thread",id)));
                await(test,()->find(ui.root,label)!=null && find(ui.root,"Idle")!=null,"initial "+label);
                await(test,()->find(ui.root,"older 23")!=null,"initial bottom");
                await(test,()->"Old suggestion".contentEquals(draft(ui.root).getHint()),"initial prediction");
                test.runOnMainSync(()->{
                    View row=find(ui.root,"older 23");
                    while (!(row instanceof ListView)) row=(View)row.getParent();
                    ((ListView)row).smoothScrollToPositionFromTop(1,0,300);
                });
                await(test,()->find(ui.root,"older 0")!=null && find(ui.root,"older 23")==null,"reading history");
                Thread.sleep(400);
                String text="send "+label;
                test.runOnMainSync(()->{
                    draft(ui.root).setText(text);
                    action(ui.root,"Send message").performClick();
                });
                if (label.equals("rejected") || label.equals("uncertain")) {
                    await(test,()->{
                        for (View root:android.view.inspector.WindowInspector.getGlobalWindowViews()) {
                            if (find(root,"Check this chat")==null) continue;
                            root.findViewById(android.R.id.button1).performClick();
                            return true;
                        }
                        return false;
                    },"send error");
                    await(test,()->action(ui.root,"Send message").isEnabled(),"reconnected");
                    test.runOnMainSync(()->{
                        if (!text.contentEquals(draft(ui.root).getText())) throw new AssertionError("lost draft");
                        draft(ui.root).setText("");
                    });
                    String hint=label.equals("rejected")?"Old suggestion":"Message Codex";
                    await(test,()->hint.contentEquals(draft(ui.root).getHint()),label+" hint");
                    continue;
                }
                if (label.equals("delayed")) {
                    await(test,()->find(ui.root,"Pending")!=null && find(ui.root,text)!=null,"local bubble");
                    test.runOnMainSync(()->{
                        if (!"Message Codex".contentEquals(draft(ui.root).getHint()))
                            throw new AssertionError("suggestion visible on acknowledgement");
                    });
                    await(test,()->find(ui.root,"stale snapshot")!=null,"stale prediction delivery");
                    test.runOnMainSync(()->{
                        if (!"Message Codex".contentEquals(draft(ui.root).getHint()))
                            throw new AssertionError("previous suggestion visible after send");
                    });
                }
                await(test,()->find(ui.root,"Working")!=null && find(ui.root,text)!=null &&
                    draft(ui.root).length()==0 && find(ui.root,"Pending")==null,"confirmed "+label);
                Thread.sleep(2300);
                await(test,()->find(ui.root,label)!=null && "Next suggestion".contentEquals(draft(ui.root).getHint()),"next suggestion "+label);
            }
        } finally {
            test.runOnMainSync(ui::finish);
            vault.forget(pc);
        }
    }
    static void run(Instrumentation test,String fixture) throws Exception {
        Context app=test.getTargetContext();
        if (!"ranchu".equals(android.os.Build.HARDWARE)) throw new AssertionError("Emulator only");
        android.net.ConnectivityManager cm=app.getSystemService(android.net.ConnectivityManager.class);
        android.net.NetworkCapabilities before=cm.getNetworkCapabilities(cm.getActiveNetwork());
        if (before==null || !before.hasTransport(android.net.NetworkCapabilities.TRANSPORT_WIFI))
            throw new AssertionError("Start on emulator Wi-Fi");
        String[] parts=fixture.split(":",2);
        Pc pc=new Pc("10.0.2.2:"+parts[0],"fixture",Base64.getDecoder().decode(parts[1]));
        Vault vault=new Vault(app);
        if(vault.load()!=null) throw new AssertionError("Use an empty emulator");
        Pc second=new Pc("10.0.2.3:8732","other",new byte[]{4,5,6});
        vault.save(second);
        vault.setDictation(second,false);
        vault.save(pc);
        Alerts.prefs(app).edit().putBoolean("enabled",true).apply();
        MainActivity ui=(MainActivity)test.startActivitySync(new Intent(app,MainActivity.class).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
        String key="device/"+Alerts.key(pc);
        try {
            await(test,()->Alerts.prefs(app).getLong(key,0)>0,"initial notifications");
            Thread.sleep(700);
            pull(test,ui);
            pull(test,ui);
            await(test,()->find(ui.root,"Recovered list")!=null,"stalled list retry");
            test.runOnMainSync(()->{
                if(action(ui.root,"Clear search").isShown()) throw new AssertionError("Empty search has clear icon");
                EditText search=draft(ui.root);
                search.requestFocus();
                search.setText("Fixture");
            });
            await(test,()->action(ui.root,"Clear search").isShown() && find(ui.root,"Fixture result")!=null,"filtered list");
            test.runOnMainSync(()->action(ui.root,"Clear search").performClick());
            await(test,()->draft(ui.root).hasFocus() && draft(ui.root).length()==0 &&
                !action(ui.root,"Clear search").isShown() && find(ui.root,"Recovered list")!=null,"clear search");
            test.runOnMainSync(()->{
                View title=(View)find(ui.root,"CoDirex").getParent();
                if(title.isClickable())throw new AssertionError("Title opens settings");
                action(ui.root,"Settings").performClick();
            });
            await(test,()->find(ui.root,"Add computer")!=null && draft(ui.root).length()==0 &&
                find(ui.root,"8731")!=null && find(ui.root,second.address)==null && find(ui.root,"✓")==null &&
                find(ui.root,"Notifications")!=null && find(ui.root,"Cache")!=null &&
                find(ui.root,"Forget")==null && find(ui.root,"Rename")==null && find(ui.root,"Edit IP")==null &&
                ((View)find(ui.root,pc.address).getParent().getParent()).getTop()>find(ui.root,"Active computer").getBottom(),
                "computer list and blank new address");
            Thread.sleep(750);
            test.runOnMainSync(()->{
                TextView pause=find(ui.root,"Pause notifications for 1 hour");
                long pauseStart=System.currentTimeMillis();
                pause.performClick();
                long end=Alerts.pausedUntil(app);
                if(end<pauseStart+3600000L || end>System.currentTimeMillis()+3600000L ||
                    !Alerts.enabled(app) || !Alerts.muted(app,100,100))throw new AssertionError("Pause");
                pause.performClick();
                if(Alerts.pausedUntil(app)!=0 || Alerts.muted(app,100,100))throw new AssertionError("Resume");
                Alerts.prefs(app).edit().putLong("pauseFrom",pauseStart-3610000).putLong("pauseUntil",pauseStart-10000).apply();
                if(Alerts.pausedUntil(app)!=0 || Alerts.muted(app,100,100) || !Alerts.muted(app,80,100))
                    throw new AssertionError("Pause expiry and reconnect");
                ((View)find(ui.root,pc.address).getParent().getParent()).performClick();
                if(find(ui.root,second.address)==null)throw new AssertionError("Expand list");
                if(action(ui.root,"Dictation  ·  Local")!=null || action(ui.root,"Dictation  ·  Choose")!=null)
                    throw new AssertionError("Dictation outside long press");
                ((View)find(ui.root,second.address).getParent().getParent()).performLongClick();
            });
            Thread.sleep(700);
            test.runOnMainSync(()->{
                View engine=action(ui.root,"Dictation  ·  Local");
                LinearLayout bar=(LinearLayout)engine.getParent();
                String[] labels={"Rename","Edit IP","Dictation","Forget"};
                if(bar.getOrientation()!=LinearLayout.HORIZONTAL || bar.getChildCount()!=labels.length)
                    throw new AssertionError("Expected one row of computer actions");
                for(int i=0;i<labels.length;i++){
                    TextView option=(TextView)bar.getChildAt(i);
                    if(!labels[i].contentEquals(option.getText()) || option.getLineCount()!=1)
                        throw new AssertionError("Computer action layout");
                }
                engine.performClick();
            });
            await(test,()->{
                for(View root:android.view.inspector.WindowInspector.getGlobalWindowViews())
                    if(find(root,"Dictation  ·  "+second.address)!=null) {
                        root.findViewById(android.R.id.button1).performClick();
                        return true;
                    }
                return false;
            },"inactive dictation dialog");
            await(test,()->action(ui.root,"Dictation  ·  ChatGPT")!=null,"inactive dictation changed");
            if(!Vault.same(vault.load(),pc) || vault.chatGPTDictation(pc)!=null ||
                !Boolean.TRUE.equals(vault.chatGPTDictation(second)))throw new AssertionError("Wrong dictation computer");
            test.runOnMainSync(()->{
                ((View)find(ui.root,pc.address).getParent().getParent()).performClick();
                if(find(ui.root,second.address)!=null)throw new AssertionError("Collapse list");
                ((View)find(ui.root,pc.address).getParent().getParent()).performClick();
                ((View)find(ui.root,second.address).getParent().getParent()).performClick();
                if(find(ui.root,"Settings")==null || find(ui.root,pc.address)!=null ||
                    action(ui.root,"Dictation  ·  ChatGPT")!=null)throw new AssertionError("Stay on selected computer");
                ((View)find(ui.root,second.address).getParent().getParent()).performLongClick();
                if(action(ui.root,"Dictation  ·  ChatGPT")==null)throw new AssertionError("Saved dictation");
                ((View)find(ui.root,second.address).getParent().getParent()).performClick();
                ((View)find(ui.root,pc.address).getParent().getParent()).performClick();
                if(find(ui.root,second.address)!=null || action(ui.root,"Dictation  ·  Choose")!=null)
                    throw new AssertionError("Restore original computer in Settings");
            });
            test.runOnMainSync(()->((View)find(ui.root,pc.address).getParent().getParent()).performLongClick());
            await(test,()->find(ui.root,"Rename")!=null && find(ui.root,"Edit IP")!=null &&
                find(ui.root,"Forget")!=null && action(ui.root,"Dictation  ·  Choose")!=null &&
                find(ui.root,"Computer name")==null,"computer actions");
            Thread.sleep(650);
            test.runOnMainSync(()->find(ui.root,"Rename").performClick());
            await(test,()->find(ui.root,"Computer name")!=null,"rename page");
            test.runOnMainSync(()->draft(ui.root).setText("Studio PC"));
            Thread.sleep(800);
            test.runOnMainSync(()->find(ui.root,"Save").performClick());
            await(test,()->find(ui.root,"Studio PC")!=null && draft(ui.root).length()==0,"renamed");
            test.runOnMainSync(()->{
                if(find(ui.root,"Edit IP")!=null)throw new AssertionError("Address action outside long press");
                ((View)find(ui.root,"Studio PC").getParent().getParent()).performLongClick();
            });
            Thread.sleep(700);
            test.runOnMainSync(()->find(ui.root,"Edit IP").performClick());
            await(test,()->find(ui.root,"10.0.2.2")!=null,"edit existing IP");
            test.runOnMainSync(ui::onBackPressed);
            await(test,()->find(ui.root,"Studio PC")!=null && draft(ui.root).length()==0,"return to settings");
            test.runOnMainSync(()->((View)find(ui.root,"Studio PC").getParent().getParent()).performClick());
            Thread.sleep(650);
            test.runOnMainSync(()->((View)find(ui.root,second.address).getParent().getParent()).performLongClick());
            test.runOnMainSync(()->find(ui.root,"Edit IP").performClick());
            await(test,()->find(ui.root,"10.0.2.3")!=null,"inactive IP");
            test.runOnMainSync(()->{
                draft(ui.root).setText("10.0.2.9");
                find(ui.root,"Save address").performClick();
            });
            await(test,()->find(ui.root,"Studio PC")!=null,"return to collapsed list");
            test.runOnMainSync(()->((View)find(ui.root,"Studio PC").getParent().getParent()).performClick());
            await(test,()->find(ui.root,"10.0.2.9:8732")!=null && draft(ui.root).length()==0,"saved inactive IP");
            if(!Vault.same(vault.load(),pc))throw new AssertionError("Address edit switched computers");
            test.runOnMainSync(()->{
                ((View)find(ui.root,"10.0.2.9:8732").getParent().getParent()).performLongClick();
                find(ui.root,"Forget").performClick();
            });
            await(test,()->{
                for(View root:android.view.inspector.WindowInspector.getGlobalWindowViews()) {
                    if(find(root,"Forget computer?")!=null) return true;
                }
                return false;
            },"forget confirmation");
            if(vault.all().size()!=2)throw new AssertionError("Removed before confirmation");
            test.runOnMainSync(()->{
                for(View root:android.view.inspector.WindowInspector.getGlobalWindowViews())
                    if(find(root,"Forget computer?")!=null)find(root,"Forget").performClick();
            });
            await(test,()->find(ui.root,"10.0.2.9:8732")==null && find(ui.root,"Studio PC")!=null,"forget inactive");
            if(!Vault.same(vault.load(),pc) || vault.all().size()!=1)throw new AssertionError("Forgot wrong computer");
            test.runOnMainSync(()->{
                View cache=find(ui.root,"Cache");
                cache.requestRectangleOnScreen(new android.graphics.Rect(0,0,cache.getWidth(),cache.getHeight()+ui.dp(84)),true);
            });
            Thread.sleep(550);
            test.runOnMainSync(ui::onBackPressed);
            test.runOnMainSync(()->action(ui.root,"Usage").performClick());
            await(test,()->find(ui.root,"64% used")!=null && find(ui.root,"5 hours")==null &&
                find(ui.root,"50% of the week elapsed")!=null,"usage snapshot");
            await(test,()->find(ui.root,"Refresh")==null && find(ui.root,"1 available")!=null &&
                find(ui.root,"Use reset")==null,"no expiry, no action");
            pull(test,ui);
            await(test,()->find(ui.root,"Use reset")!=null,"usage pull");
            Thread.sleep(850);
            test.runOnMainSync(()->find(ui.root,"Use reset").performClick());
            Thread.sleep(650);
            respond(test,android.R.id.button2);
            Thread.sleep(400);
            test.runOnMainSync(()->find(ui.root,"Use reset").performClick());
            respond(test,android.R.id.button1);
            await(test,()->find(ui.root,"Usage limits reset.")!=null && find(ui.root,"0 available")!=null &&
                find(ui.root,"Use reset")==null,"reset balance");
            Thread.sleep(550);
            test.runOnMainSync(ui::onBackPressed);
            test.runOnMainSync(()->action(ui.root,"New chat").performClick());
            await(test,()->find(ui.root,"No project  ▾")!=null,"standalone new chat");
            await(test,()->action(ui.root,"Chat permissions · Computer default · Auto-review")!=null &&
                action(ui.root,"Attach files and images").isEnabled() && action(ui.root,"Dictate").isEnabled() &&
                action(ui.root,"Fixture")!=null,"new chat controls");
            test.runOnMainSync(()->action(ui.root,"Chat permissions · Computer default · Auto-review").performClick());
            await(test,()->{
                for(View root:android.view.inspector.WindowInspector.getGlobalWindowViews()) {
                    if(find(root,"Computer default")!=null && find(root,"Default permissions")!=null && find(root,"Full access")!=null &&
                       find(root,"Auto-review")!=null && find(root,"Read only")!=null)return true;
                }
                return false;
            },"permission choices");
            Thread.sleep(850);
            test.runOnMainSync(()->{
                for(View root:android.view.inspector.WindowInspector.getGlobalWindowViews()) {
                    TextView label=find(root,"Read only");
                    if(label!=null) ((View)label.getParent().getParent()).performClick();
                }
            });
            await(test,()->action(ui.root,"Chat permissions · Read only")!=null,"read only selected");
            test.runOnMainSync(()->{
                EditText field=draft(ui.root);
                field.requestFocus();
                MainActivity.composerHint(field,"Continue checking the layout and compare the next two screenshots");
            });
            await(test,()->(draft(ui.root).getGravity() & Gravity.VERTICAL_GRAVITY_MASK)==Gravity.TOP,
                    "wrapped hint caret at first line");
            Thread.sleep(800);
            test.runOnMainSync(()->MainActivity.composerHint(draft(ui.root),"Message Codex"));
            await(test,()->(draft(ui.root).getGravity() & Gravity.VERTICAL_GRAVITY_MASK)==Gravity.CENTER_VERTICAL,
                    "short hint caret centered");
            test.runOnMainSync(()->{
                draft(ui.root).setText("First draft");
                action(ui.root,"Send message").performClick();
            });
            await(test,()->find(ui.root,"Fixture rejected creation. Check Recent chats before trying again.")!=null &&
                draft(ui.root).isEnabled() && draft(ui.root).getText().toString().equals("First draft"),"failed creation retains draft");
            test.runOnMainSync(()->find(ui.root,"No project  ▾").performClick());
            await(test,()->{
                for(View root:android.view.inspector.WindowInspector.getGlobalWindowViews()) {
                    TextView label=find(root,"Other workspace");
                    if(label!=null && label.getParent() instanceof ListView options) {
                        options.performItemClick(label,1,1);
                        return true;
                    }
                }
                return false;
            },"project chooser");
            await(test,()->action(ui.root,"Chat permissions · Computer default · Full access")!=null &&
                find(ui.root,"Other workspace  ▾")!=null && action(ui.root,"Fixture")!=null,"reset override on project switch");
            Thread.sleep(550);
            test.runOnMainSync(()->action(ui.root,"Send message").performClick());
            await(test,()->find(ui.root,"Inherited. Check Recent chats before trying again.")!=null,"keep profile unset");
            test.runOnMainSync(ui::onBackPressed);
            test.runOnMainSync(()->ui.route(new Intent().putExtra("computer",Alerts.key(pc)).putExtra("thread","11111111-1111-4111-8111-111111111111")));
            await(test,()->find(ui.root,"Session 1")!=null,"initial chat");
            await(test,()->find(ui.root,"Reconnect")!=null && find(ui.root,"Reconnect").isShown(),"chat disconnect");
            await(test,()->find(ui.root,"Disconnected")!=null &&
                find(ui.root,"Disconnected").getCurrentTextColor()==Ui.RED,"red disconnected label");
            test.runOnMainSync(()->{
                draft(ui.root).setText("Unsent draft");
                find(ui.root,"Reconnect").performClick();
            });
            await(test,()->find(ui.root,"Reconnecting…")!=null &&
                find(ui.root,"Reconnecting…").getCurrentTextColor()==Ui.MUTED,"muted manual retry label");
            Thread.sleep(650);
            test.runOnMainSync(()->find(ui.root,"Reconnect").performClick());
            await(test,()->find(ui.root,"Session 3")!=null && !find(ui.root,"Reconnect").isShown() &&
                find(ui.root,"Unsent draft")!=null,"manual chat reconnect");
            Thread.sleep(500);
            long previous=Alerts.prefs(app).getLong(key,0);
            try (android.os.ParcelFileDescriptor fd=test.getUiAutomation().executeShellCommand("svc wifi disable")) {
                await(test,()->find(ui.root,"Session 3")==null && find(ui.root,"Idle")!=null &&
                    Alerts.prefs(app).getLong(key,0)>previous,"mobile data reconnect");
                android.net.NetworkCapabilities after=cm.getNetworkCapabilities(cm.getActiveNetwork());
                if (after==null || !after.hasTransport(android.net.NetworkCapabilities.TRANSPORT_CELLULAR))
                    throw new AssertionError("Cellular handoff missing");
            }
        } finally {
            test.getUiAutomation().executeShellCommand("svc wifi enable").close();
            test.runOnMainSync(ui::finish);
            Alerts.configure(app,false);
            vault.forget(pc);
            vault.forget(second);
        }
    }
}
