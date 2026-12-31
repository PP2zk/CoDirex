package dev.direct.codex;

import org.json.JSONObject;

public final class Smoke {
    static void checkEndpoint() throws Exception {
        String modelLabel=java.util.Base64.getUrlEncoder().withoutPadding().encodeToString(
            "Xiaomi 14 Pro".getBytes(java.nio.charset.StandardCharsets.UTF_8));
        if(!modelLabel.equals(Pc.modelHeader("xiaomi","14 Pro")) ||
           !modelLabel.equals(Pc.modelHeader("Xiaomi","Xiaomi 14 Pro")) ||
           Pc.modelHeader("Xiaomi","unknown")!=null) throw new AssertionError("Phone model label");
        if (!Pc.originalHash("\u91cd\u53d1\n  ").equals("1776fd29a40674b27a5a76e1060f77e0c7c14eff3dfca3087d3b97b3179e369b"))
            throw new AssertionError("Edit hash must preserve Unicode and whitespace");
        if(!Pc.modelHeader(null,"Example Phone").equals(Pc.marketHeader("EX123"," Example Phone ")) ||
           Pc.marketHeader("EX123","EX123")!=null || Pc.marketHeader("code","unknown")!=null ||
           Pc.marketHeader("code"," ")!=null || Pc.marketHeader("code",null)!=null)
            throw new AssertionError("Phone market name");
        String ip = "192.0.2.175";
        if (!Pc.normalize(ip).equals(ip + ":8731")) throw new AssertionError("Default port");
        for (String port : new String[]{"1", "8731", "54321", "65535"}) {
            String saved = ip + ":" + port;
            if (!Pc.endpoint(ip, port).equals(saved) || !Pc.normalize(saved).equals(saved))
                throw new AssertionError("Endpoint mismatch");
        }
        for (String[] invalid : new String[][]{{ip,""}, {ip,"0"}, {ip,"65536"}, {ip,"abc"},
                {"192.168.1.256","8731"}, {ip + ":8731","8731"}}) {
            try {
                Pc.endpoint(invalid[0],invalid[1]);
                throw new AssertionError("Accepted invalid input");
            } catch (Pc.Failure expected) { }
        }
        System.out.println("IP address and port checks passed");
    }

    static JSONObject slice(int id,String text) throws Exception {
        return new JSONObject().put("sliceId","t"+id).put("nextCursor",id==1?"":"before"+id)
            .put("messages",new org.json.JSONArray().put(new JSONObject().put("id","m"+id).put("text",text)));
    }

    static void checkPager() throws Exception {
        TurnPager opening=new TurnPager();
        JSONObject empty=slice(2,"").put("messages",new org.json.JSONArray()).put("sliceStatus","inProgress");
        if (!opening.latest(empty,true) || !"before2".equals(opening.cursor) || !opening.append(slice(1,"prior")))
            throw new AssertionError("empty head blocked previous turn");
        java.util.LinkedHashMap<String,JSONObject> visible=new java.util.LinkedHashMap<>();
        opening.collect(visible);
        if (visible.size()!=1 || !visible.containsKey("m1") || opening.latest(slice(2,"first"),false))
            throw new AssertionError("first item reset older pages");
        opening.latest(slice(2,"first"),false);
        visible.clear();
        opening.collect(visible);
        if (!new java.util.ArrayList<>(visible.keySet()).equals(java.util.List.of("m1","m2")))
            throw new AssertionError("empty head reconciliation");

        TurnPager pager=new TurnPager();
        JSONObject full=slice(16,"live");
        full.getJSONArray("messages").put(new JSONObject().put("id","tail"));
        if (!pager.latest(full,false)) throw new AssertionError("missing initial turn");
        java.util.LinkedHashMap<String,JSONObject> merged=new java.util.LinkedHashMap<>();
        pager.collect(merged);
        if (merged.size()!=2 || !"live".equals(merged.get("m16").getString("text")) || pager.remaining!=4)
            throw new AssertionError("incomplete initial turn");
        for(int n=15;n>=12;n--) {
            if (pager.remaining!=n-11 || !pager.append(slice(n,"older"))) throw new AssertionError("initial page");
            if (pager.latest(slice(16,"poll"),false)) throw new AssertionError("poll reset history");
        }
        if (pager.remaining!=0 || !"before12".equals(pager.cursor)) throw new AssertionError("initial cursor");
        pager.pull();
        for (int n=11;n>=2;n--) {
            if (n==6) { pager.failed=true; pager.pull(); }
            if (pager.remaining!=n-1 || !pager.append(slice(n,"history"))) throw new AssertionError("pull budget");
        }
        if (pager.remaining!=0 || !"before2".equals(pager.cursor)) throw new AssertionError("pull cursor");
        pager.latest(slice(17,"new"),false);
        pager.append(slice(16,"final"));
        java.util.LinkedHashMap<String,JSONObject> messages=new java.util.LinkedHashMap<>();
        pager.collect(messages);
        if (messages.size()!=16 || !messages.keySet().iterator().next().equals("m2") ||
            !messages.get("m16").getString("text").equals("final") || pager.remaining!=0)
            throw new AssertionError("lost previous pages");
        pager.pull();
        pager.append(slice(1,"oldest"));
        if (!pager.cursor.isEmpty() || pager.remaining!=0) throw new AssertionError("end");
        pager.latest(slice(3,"edited"),true);
        messages.clear();
        pager.collect(messages);
        if (messages.size()!=1) throw new AssertionError("stale history after edit");
    }

    static void checkActivity() throws Exception {
        JSONObject user=new JSONObject().put("sourceTurn","a").put("role","user");
        JSONObject progress=new JSONObject().put("sourceTurn","a").put("role","assistant");
        JSONObject tool=new JSONObject().put("sourceTurn","a").put("role","tool");
        JSONObject steer=new JSONObject(user.toString());
        JSONObject answer=new JSONObject(progress.toString());
        JSONObject running=new JSONObject().put("sourceTurn","b").put("role","assistant");
        JSONObject error=new JSONObject().put("role","system").put("sourceTurn","a");
        JSONObject one=new JSONObject().put("sourceTurn","a").put("role","media");
        JSONObject two=new JSONObject(one.toString()), three=new JSONObject(one.toString());
        JSONObject four=new JSONObject(one.toString()).put("sourceTurn","b");
        var strips=new java.util.IdentityHashMap<JSONObject,java.util.List<JSONObject>>();
        var grouped=TurnActivity.galleries(java.util.List.of(user,one,tool,progress,two,steer,three,four),strips);
        if(!grouped.equals(java.util.List.of(user,one,tool,progress,steer,three,four)) ||
            strips.size()!=3 || !strips.get(one).equals(java.util.List.of(one,two)))
            throw new AssertionError("media gallery boundaries");
        var history=java.util.List.of(user,progress,tool,steer,error,answer,running);
        if (!TurnActivity.visible(history,java.util.Set.of()).equals(history)) throw new AssertionError("live turn hidden");
        answer.put("finalReply",true);
        var closed=TurnActivity.visible(history,java.util.Set.of());
        if (closed.size()!=6 || !closed.get(1).getString("role").equals("activity") ||
            !closed.subList(2,6).equals(java.util.List.of(steer,error,answer,running)))
            throw new AssertionError("wrong folded activity");
        var opened=TurnActivity.visible(history,java.util.Set.of("a"));
        opened.remove(1);
        if (!opened.equals(history)) throw new AssertionError("lost transcript order");
        running.put("finalReply",true);
        if (TurnActivity.visible(java.util.List.of(user,answer,running),java.util.Set.of()).size()!=3)
            throw new AssertionError("empty toggle");
        JSONObject other=new JSONObject(tool.toString()).put("sourceTurn","b");
        var both=TurnActivity.visible(java.util.List.of(progress,answer,other,running),java.util.Set.of("a"));
        if (both.size()!=5 || both.contains(other) || !both.contains(progress))
            throw new AssertionError("cross-turn expansion");
    }

    static JSONObject row(String turn,String role,String id) throws Exception {
        return new JSONObject().put("sourceTurn",turn).put("role",role).put("id",id);
    }

    static void checkCaptionRetry() throws Exception {
        var calls=new java.util.ArrayList<JSONObject>();
        for (int i=0;i<6;i++) calls.add(row("turn","tool","call"+i).put("activityGroup","group")
            .put("toolStatus",i==4?"failed":"completed").put("toolFailed",i==4));
        var messages=new org.json.JSONArray(calls);
        var page=new JSONObject().put("turnId","turn").put("status","active").put("messages",messages);
        var first=calls.get(0);
        var retry=calls.get(5);
        for (String status:new String[]{"inProgress","completed"}) {
            retry.put("toolStatus",status);
            var live=ChatState.activity(page);
            if (!live.ownsGroup(first,calls) || live.footer()) throw new AssertionError("lost retry caption");
        }
        retry.put("browserComplete",true);
        if (ChatState.activity(page).ownsGroup(first,calls)) throw new AssertionError("browser caption revived");
        retry.remove("browserComplete");
        page.put("status","waitingOnApproval");
        var paused=ChatState.activity(page);
        if (!paused.ownsGroup(first,calls) || !paused.paused() || paused.footer()) throw new AssertionError("approval");
        page.put("status","active");
        messages.put(row("turn","assistant","progress"));
        var ended=ChatState.activity(page);
        if (ended.ownsGroup(first,calls) || !ended.footer() || !ChatState.failed(calls.get(4)))
            throw new AssertionError("past caption after failed call and successful retry");
        messages.put(row("turn","tool","new").put("activityGroup","other").put("toolStatus","inProgress"));
        if (ChatState.activity(page).ownsGroup(first,calls)) throw new AssertionError("old caption revived");
        page.put("status","idle");
        if (ChatState.activity(page).ownsGroup(first,calls)) throw new AssertionError("idle caption");
    }

    static void checkResumeActivity() throws Exception {
        checkCaptionRetry();
        JSONObject prompt=row("t1","user","prompt"), answer=row("t3","assistant","answer").put("finalReply",true);
        var early=new org.json.JSONArray().put(prompt);
        for (int i=0;i<39;i++) {
            if (i==25) early.put(row("t1","assistant","update"));
            early.put(row("t1","tool","tool"+i));
        }
        JSONObject initial=slice(1,"").put("sliceStatus","interrupted").put("messages",early);
        JSONObject middle=slice(2,"").put("sliceStatus","interrupted").put("messages",new org.json.JSONArray());
        var late=new org.json.JSONArray().put(row("t3","tool","last")).put(answer);
        JSONObject resume=slice(3,"").put("sliceStatus","completed").put("messages",late);
        TurnPager pager=new TurnPager();
        pager.latest(resume,true);
        if (!pager.append(middle) || !pager.append(initial)) throw new AssertionError("resume pages");
        var messages=new java.util.LinkedHashMap<String,JSONObject>();
        pager.collect(messages);
        var all=new java.util.ArrayList<>(messages.values());
        var owners=pager.activityOwners();
        if (!"t3".equals(TurnActivity.visibleTurn(prompt,owners)))
            throw new AssertionError("latest resumed prompt would show an edit warning");
        if (!"t3".equals(TurnActivity.visibleTurn(answer,owners)))
            throw new AssertionError("ordinary latest turn changed");
        var folded=TurnActivity.visible(all,java.util.Set.of(),owners);
        if (folded.size()!=3 || folded.get(0)!=prompt || !folded.get(1).getString("sourceTurn").equals("t3") ||
            folded.get(2)!=answer) throw new AssertionError("header after interrupted tools");
        var expanded=TurnActivity.visible(all,java.util.Set.of("t3"),owners);
        expanded.remove(1);
        if (!expanded.equals(all)) throw new AssertionError("resume reordered tools");
        pager.latest(new JSONObject(resume.toString()).put("messages",
            new org.json.JSONArray().put(row("t3","user","new")).put(answer)),false);
        if (!pager.activityOwners().isEmpty()) throw new AssertionError("new prompt merged");
        if ("t3".equals(TurnActivity.visibleTurn(prompt,pager.activityOwners())))
            throw new AssertionError("older prompt lost edit warning");
        pager.latest(new JSONObject(resume.toString()).put("opensWithUser",true),false);
        if (!pager.activityOwners().isEmpty()) throw new AssertionError("hidden opening prompt merged");
        pager.latest(new JSONObject(resume.toString()).put("opensWithUser",false).put("messages",
            new org.json.JSONArray().put(row("t3","user","steer")).put(answer)),false);
        if (!"t3".equals(pager.activityOwners().get("t1"))) throw new AssertionError("steer split resumed work");
        pager.latest(resume,false);
        middle.put("sliceStatus","completed");
        if (pager.activityOwners().containsKey("t1") && "t3".equals(pager.activityOwners().get("t1")))
            throw new AssertionError("crossed a completion");
        middle.put("sliceStatus","failed");
        if (!pager.activityOwners().isEmpty()) throw new AssertionError("crossed failed turn");
        pager.latest(initial,true);
        pager.latest(resume,false);
        if (!pager.activityOwners().isEmpty()) throw new AssertionError("crossed unknown page gap");
    }

    public static void main(String[] args) throws Exception {
        checkResumeActivity();
        checkActivity();
        checkPager();
        JSONObject first=slice(16,"question").put("headId","t16");
        JSONObject update=new JSONObject().put("turn","t16").put("partial",
            new JSONObject().put("id","reply").put("streaming",true).put("text","A"));
        JSONObject streamed=TurnPager.partial(first,update);
        streamed.put("sliceStatus","inProgress");
        update=new JSONObject(update.toString());
        update.getJSONObject("partial").put("text","ABC");
        JSONObject next=TurnPager.partial(streamed,update);
        if (first.getJSONArray("messages").length()!=1 || next.getJSONArray("messages").length()!=2 ||
            !next.getJSONArray("messages").getJSONObject(1).getString("text").equals("ABC") ||
            TurnPager.partial(next,update.put("turn","stale"))!=null) throw new AssertionError("stream merge");
        update.put("turn","t16");
        for (String state:new String[]{"completed","failed","interrupted"}) {
            JSONObject terminal=new JSONObject(first.toString()).put("sliceStatus",state);
            if (TurnPager.partial(terminal,update)!=null) throw new AssertionError("late append after "+state);
        }
        JSONObject persisted=new JSONObject(first.toString()).put("sliceStatus","inProgress");
        JSONObject fixed=row("t16","assistant","reply").put("text","A");
        persisted.getJSONArray("messages").put(fixed);
        if (TurnPager.partial(persisted,update)!=null) throw new AssertionError("persisted row overwritten by longer delta");
        persisted.remove("sliceStatus");
        fixed.put("finalReply",true);
        update.getJSONObject("partial").put("id","other");
        if (TurnPager.partial(persisted,update)!=null) throw new AssertionError("late append after final reply");
        JSONObject tool=row("t16","tool","call").put("text","truncated…").put("toolStatus","inProgress");
        org.json.JSONArray tools=new org.json.JSONArray().put(tool)
            .put(row("t16","assistant","comment")).put(row("t16","tool","literal").put("text","literal · inProgress"));
        if (!"call".equals(ChatState.activeTool("t16",tools))) throw new AssertionError("running tool");
        tool.put("toolStatus","completed");
        if (!ChatState.activeTool("t16",tools).isEmpty()) throw new AssertionError("literal suffix");
        for (String order:new String[]{"waitingOnApproval,waitingOnUserInput","waitingOnUserInput,waitingOnApproval"}) {
            JSONObject page=new JSONObject().put("status","active").put("activeFlags",new org.json.JSONArray(order.split(",")));
            if (!"bothPending".equals(ChatState.mode(page))) throw new AssertionError("lost active flag");
        }
        checkEndpoint();
        if (!ChatState.attachmentNotice(false,false,true).contains("still loading")
                || !ChatState.attachmentNotice(false,false,false).contains("Reconnect")
                || !ChatState.attachmentNotice(false,true,false).contains("unavailable")
                || ChatState.attachmentNotice(true,true,false)!=null
                || ChatState.attachmentNotice(true,false,true)!=null)
            throw new AssertionError("Attachment availability during chat loading and reconnect");
        if (args.length == 0) return;
        Pc pc = Pc.fresh(args[0]);
        for (int i=0; ; i++) {
            boolean ok = pc.pair();
            if (i == 0) System.out.println("Pairing code " + pc.code());
            if (ok) break;
            if (i >= 15) throw new IllegalStateException("Timed out");
            Thread.sleep(1000);
        }
        Pc saved = new Pc(args[0],pc.token,pc.certificate());
        JSONObject page = saved.post("/threads", new JSONObject());
        System.out.println("Threads: " + page.getJSONArray("data").length());
        if (page.getJSONArray("data").length() > 0) {
            String id = page.getJSONArray("data").getJSONObject(0).getString("id");
            JSONObject chat = saved.chat(new JSONObject().put("id", id));
            if (!chat.optBoolean("slice")) throw new AssertionError("Expected single turn");
            if (!chat.getString("id").equals(id)) throw new AssertionError("Wrong thread");
            System.out.println("Chat messages: " + chat.getJSONArray("messages").length());
        }
        Pc replacement=Pc.fresh(args[0]);
        javax.crypto.SecretKey proof=pc.replacementKey();
        for(int i=0; ; i++) {
            boolean ok=replacement.pair(cert -> java.util.Arrays.equals(cert,pc.certificate()) ? proof : null);
            if(i==0) System.out.println("Replacement code "+replacement.code());
            if(ok) break;
            if(i>=15) throw new AssertionError("Replacement timed out");
            Thread.sleep(250);
        }
        replacement.post("/threads",new JSONObject());
        boolean[] revoked={false};
        saved.onUnpaired=()->revoked[0]=true;
        saved.socketClosing(1000,"unpaired");
        saved.socketClosing(4001,"other");
        if(revoked[0]) throw new AssertionError("Ordinary close cleared pairing");
        saved.socketClosing(4001,"unpaired");
        if(!revoked[0]) throw new AssertionError("Ignored immediate revocation");
        revoked[0]=false;
        saved.checkPairing(401,null);
        saved.checkPairing(503,"unpaired");
        if(revoked[0]) throw new AssertionError("Transient failure cleared pairing");
        try {
            saved.post("/threads",new JSONObject());
            throw new AssertionError("Old login still active");
        } catch (Pc.Failure expected) {
            if (!revoked[0]) throw new AssertionError("Missing revocation signal");
            System.out.println("Previous login revoked");
        }
        byte[] bad = pc.certificate();
        bad[0] ^= 1;
        try {
            new Pc(args[0], pc.token, bad).post("/threads", new JSONObject());
            throw new AssertionError("Wrong certificate accepted");
        } catch (javax.net.ssl.SSLException expected) {
            System.out.println("Pin mismatch rejected");
        }
    }
}
