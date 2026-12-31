package dev.direct.codex;

import android.app.Activity;
import android.app.Instrumentation;
import android.content.Context;
import android.os.Bundle;

// Opt-in Android Keystore and pairing lifecycle check on a disposable emulator.
public final class StateCheck extends Instrumentation {
    private boolean math,requests,preview,cache,reads,questions;
    private String mermaid,fixture,handoff,uploads,heartbeat,send,edit;
    private Bundle timing;
    @Override public void onCreate(Bundle args) {
        super.onCreate(args);
        mermaid=args.getString("mermaid");
        math="yes".equals(args.getString("math"));
        requests="yes".equals(args.getString("requests"));
        questions="yes".equals(args.getString("questions"));
        reads="yes".equals(args.getString("reads"));
        cache="yes".equals(args.getString("cache"));
        fixture=args.getString("fixture");
        handoff=args.getString("handoff");
        send=args.getString("send");
        edit=args.getString("edit");
        uploads=args.getString("uploads");
        heartbeat=args.getString("heartbeat");
        if (args.containsKey("timing")) timing=args;
        preview="yes".equals(args.getString("preview"));
        if ("yes".equals(args.getString("disposable"))) start();
        else finish(Activity.RESULT_CANCELED,new Bundle());
    }

    @Override public void onStart() {
        Bundle result=new Bundle();
        try {
            if (mermaid!=null) {
                result.putString("checks",DiagramCheck.run(this,mermaid));
                finish(Activity.RESULT_OK,result);
                return;
            }
            if (math) {
                MathCheck.run(this);
                result.putString("checks","Math passed");
                finish(Activity.RESULT_OK,result);
                return;
            }
            if (edit!=null) {
                String[] parts=edit.split(":",2);
                Pc host=new Pc("10.0.2.2:"+parts[0],"fixture",java.util.Base64.getDecoder().decode(parts[1]));
                for (String mode:new String[]{"reject","late","timeout"}) {
                    var payload=new org.json.JSONObject().put("id","chat").put("action","edit").put("requestId",mode);
                    long start=System.nanoTime();
                    String outcome="late";
                    try {
                        LiveSocket.submitEdit(host,payload,start+LiveSocket.EDIT_TIMEOUT);
                    } catch(Pc.EditRejected e) { outcome="reject"; }
                    catch(Pc.Failure e) { outcome="timeout"; }
                    long ms=(System.nanoTime()-start)/1000000;
                    if (!mode.equals(outcome) || (mode.equals("reject")?ms>5000:
                            mode.equals("late")?ms<17000 || ms>=20000:ms<19500 || ms>21500))
                        throw new AssertionError(mode+" returned "+outcome+" after "+ms);
                    result.putLong(mode,ms);
                }
                finish(Activity.RESULT_OK,result);
                return;
            }
            if (heartbeat!=null) {
                ReplyReadCheck.heartbeat(this,heartbeat,preview);
                result.putString("checks","Heartbeat summary passed");
                finish(Activity.RESULT_OK,result);
                return;
            }
            if (requests) {
                RequestCheck.run(getTargetContext());
                ReplyReadCheck.checkRequestRows(this);
                result.putString("checks","Request notifications passed");
                finish(Activity.RESULT_OK,result);
                return;
            }
            if(uploads!=null) {
                result.putString("checks",UploadCheck.run(this,uploads));
                finish(Activity.RESULT_OK,result);
                return;
            }
            if (send!=null) {
                HandoffCheck.send(this,send);
                result.putString("checks","Live send and stale snapshot recovery passed");
                finish(Activity.RESULT_OK,result);
                return;
            }
            if (handoff!=null) {
                HandoffCheck.run(this,handoff);
                result.putString("checks","Repeated pull, network handoff and notification reconnect passed");
                finish(Activity.RESULT_OK,result);
                return;
            }
            if (timing!=null) {
                result.putString("checks",HistoryTiming.run(this,timing));
                finish(Activity.RESULT_OK,result);
                return;
            }
            if (questions) {
                MicCheck.run(this,preview);
                QuestionCheck.run(this);
                result.putString("checks","Microphone and agent question form passed");
                finish(Activity.RESULT_OK,result);
                return;
            }
            if (reads) {
                ReplyReadCheck.run(this);
                result.putString("checks","Reply visibility, notifications, idle status, diff summary and suggestion checks passed");
                finish(Activity.RESULT_OK,result);
                return;
            }
            if (cache) {
                ExportCacheCheck.run(this);
                result.putString("checks","Expiration, eviction, manual clear and active readers passed");
                finish(Activity.RESULT_OK,result);
                return;
            }
            if (preview) {
                PreviewCheck.run(this,fixture);
                result.putString("checks","Rendered local HTML and SVG");
                finish(Activity.RESULT_OK,result);
                return;
            }
            Context app=getTargetContext();
            Vault vault=new Vault(app);
            if("pair-id".equals(fixture)) {
                String tag=vault.fresh("10.0.2.2:8731").phoneTag.apply(new byte[]{1});
                if(tag==null || tag.length()!=43 || tag.equals(vault.phoneTag(new byte[]{2})))
                    throw new AssertionError("Missing or unscoped phone tag");
                result.putString("checks",tag);
                finish(Activity.RESULT_OK,result);
                return;
            }
            if (vault.load()!=null || !Alerts.prefs(app).getAll().isEmpty())
                throw new AssertionError("Use a clean test profile");
            if ("drafts".equals(fixture)) {
                DraftCheck.run(this,vault);
                result.putString("checks","Drafts passed");
                finish(Activity.RESULT_OK,result);
                return;
            }
            Pc a=new Pc("10.0.2.2:8731","a",new byte[]{1,2,3});
            Pc b=new Pc("10.0.2.3:8732","b",new byte[]{4,5,6});
            a.pairedAt=99;
            vault.save(a);
            if(!Vault.same(new Vault(app).load(),a)) throw new AssertionError("Single host migration");
            vault.setDictation(a,true);
            vault.save(b);
            if(vault.chatGPTDictation(b)!=null) throw new AssertionError("Inherited dictation consent");
            vault.setDictation(b,false);
            vault.rename(b,"Office");
            vault.rename(a," Studio PC ");
            if(!vault.load().displayName().equals("Office") || !vault.all().get(1).displayName().equals("Studio PC"))
                throw new AssertionError("Rename changed active computer");
            vault.rename(b," ");
            if(!vault.load().displayName().equals(b.address)) throw new AssertionError("Reset name");
            vault=new Vault(app);
            if(!Vault.same(vault.load(),b) || vault.all().size()!=2) throw new AssertionError("Active computer not retained");
            Alerts.replySeen(app,b,"chat","done");
            try {
                vault.updateAddress(b,a.address);
                throw new AssertionError("Duplicate address accepted");
            } catch(Pc.Failure expected) {}
            vault.save(a);
            String host=Alerts.key(a);
            org.json.JSONObject old=new org.json.JSONObject().put("id","old").put("completion","before").put("completedAt",99);
            Alerts.observe(app,host,old);
            if (Alerts.unreadMillis(app,host,old,103000)!=0 || Alerts.canNotify(app,host,old,103000)
                || !Alerts.notificationRead(app,host,"old","before")) throw new AssertionError("Pairing backlog");
            Alerts.observe(app,Alerts.key(b),old);
            if (!Alerts.canNotify(app,Alerts.key(b),old,103000)) throw new AssertionError("Reset existing host on upgrade");
            String branch="00000000-1000-7000-8000-000000000001";
            String inherited="00000000-0fff-7000-8000-000000000002";
            org.json.JSONObject fork=new org.json.JSONObject().put("id",branch).put("completion",inherited).put("completedAt",101);
            Alerts.observe(app,host,fork);
            if (Alerts.unreadMillis(app,host,fork,103000)!=0 || Alerts.canNotify(app,host,fork,103000))
                throw new AssertionError("Inherited completion");
            Alerts.latest(app).edit().putBoolean("read/"+host+"/"+branch,false).apply();
            Alerts.observe(app,host,new org.json.JSONObject().put("id",branch));
            if (!Alerts.notificationRead(app,host,branch,inherited)) throw new AssertionError("Cached branch dot");
            org.json.JSONObject fresh=new org.json.JSONObject().put("id",branch)
                .put("completion","00000000-1001-7000-8000-000000000003").put("completedAt",102);
            Alerts.observe(app,host,fresh);
            Alerts.observe(app,host,fork);
            if (!Alerts.canNotify(app,host,fresh,103000) || Alerts.unreadMillis(app,host,fresh,103000)<=0)
                throw new AssertionError("Missed new branch completion");
            Pc moved=vault.updateAddress(a,"10.0.2.8:8733");
            if(!vault.load().displayName().equals("Studio PC")) throw new AssertionError("Lost computer name");
            if(vault.all().size()!=2 || !vault.load().address.equals(moved.address)) throw new AssertionError("Address change");
            if(!Boolean.TRUE.equals(vault.chatGPTDictation(moved))) throw new AssertionError("Lost dictation setting");
            String key=Alerts.key(a)+"/chat";
            var legacy=app.getSharedPreferences("viewed.v1",Context.MODE_PRIVATE);
            legacy.edit().putString(key,"last").putString("recent/"+key,"early").putString("drawn/"+key,"drawn").apply();
            long at=100;
            for (String turn:new String[]{"early","drawn","last"}) {
                Alerts.observe(app,Alerts.key(a),new org.json.JSONObject().put("id","chat")
                    .put("completion",turn).put("completedAt",at++));
                if (!Alerts.latest(app).getBoolean("read/"+key,false)) throw new AssertionError("Legacy read lost");
            }
            if (legacy.contains(key) || legacy.contains("recent/"+key) || legacy.contains("drawn/"+key)
                || Alerts.latest(app).contains("pending/"+key)) throw new AssertionError("Matched IDs retained");
            Alerts.observe(app,Alerts.key(a),new org.json.JSONObject().put("id","chat")
                .put("completion","new").put("completedAt",at));
            if (Alerts.latest(app).getBoolean("read/"+key,true)) throw new AssertionError("Inherited read flag");
            Alerts.replySeen(app,a,"chat","new");
            if (!Alerts.latest(app).getBoolean("read/"+key,false) || Alerts.latest(app).contains("pending/"+key))
                throw new AssertionError("Latest read should not be pending");
            Alerts.replySeen(app,a,"chat","unmatched");
            Alerts.prefs(app).edit().putString("recent/"+key,"sent").apply();
            vault.forget(moved);
            if (Alerts.latest(app).contains("paired/"+host)) throw new AssertionError("Retained pairing cutoff");
            for (String prefix:new String[]{"","at/","read/","pending/"})
                if (Alerts.latest(app).contains(prefix+key)) throw new AssertionError("Retained "+prefix+" after Forget");
            if (Alerts.prefs(app).contains("recent/"+key)) throw new AssertionError("Delivery history survived Forget");
            if(vault.chatGPTDictation(a)!=null || !Boolean.FALSE.equals(vault.chatGPTDictation(b)))
                throw new AssertionError("Forget changed another dictation setting");
            if(!Vault.same(vault.load(),b) || !Alerts.notificationRead(app,Alerts.key(b),"chat","done"))
                throw new AssertionError("Forget affected other computer");
            vault.save(a);
            if(!vault.load().nickname.isEmpty()) throw new AssertionError("Name survived forget");
            b.socketClosing(4001,"unpaired");
            waitForIdleSync();
            if(!Vault.same(vault.load(),a)||vault.all().size()!=1) throw new AssertionError("Inactive revocation");
            vault.forget(a);
            if(UsagePanel.elapsed(100,100+5040*60,10080)!=50 ||
                UsagePanel.elapsed(100,0,10080)!=-1 || UsagePanel.elapsed(100,100,10080)!=-1 ||
                UsagePanel.elapsed(100,100+10080*60,10080)!=0) throw new AssertionError("Usage timing");
            for (boolean enabled:new boolean[]{true,false}) {
                runOnMainSync(()->Alerts.setPreference(app,enabled));
                Pc pc=new Pc("127.0.0.1:8731","fixture",new byte[]{1,2,3});
                vault.save(pc);
                Alerts.prefs(app).edit().putLong("device/test",1).apply();
                Alerts.replySeen(app,pc,"chat","turn");
                Alerts.replySeen(app,pc,"chat","next");
                if (!Alerts.notificationRead(app,Alerts.key(pc),"chat","turn") || !Alerts.notificationRead(app,Alerts.key(pc),"chat","next"))
                    throw new AssertionError("Lost a read during rapid completion");
                pc.socketClosing(4001,"unpaired");
                waitForIdleSync();
                if (vault.load()!=null || Alerts.enabled(app)!=enabled ||
                    Alerts.prefs(app).contains("device/test") || Alerts.notificationRead(app,Alerts.key(pc),"chat","turn"))
                    throw new AssertionError("Invalid state after revocation");
                vault.save(pc);
                if (Alerts.enabled(app)!=enabled) throw new AssertionError("Pairing changed preference");
                vault.load().checkPairing(401,"unpaired");
                waitForIdleSync();
                if (vault.load()!=null || Alerts.enabled(app)!=enabled) throw new AssertionError("Offline revocation");
            }
            Alerts.prefs(app).edit().clear().commit();
            result.putString("checks","Multiple computers, usage timing, revocation and notification preferences passed");
            finish(Activity.RESULT_OK,result);
        } catch (Throwable error) {
            result.putString("failure",error.toString());
            finish(Activity.RESULT_CANCELED,result);
        }
    }
}
