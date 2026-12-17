package dev.direct.codex;

import android.app.AlertDialog;
import android.graphics.*;
import android.os.*;
import android.view.View;
import android.widget.*;
import okhttp3.*;
import org.json.JSONObject;

import static dev.direct.codex.Ui.*;

final class UsagePanel {
    private final Ui ui;
    private final Pc host;
    private final Handler handler=new Handler(Looper.getMainLooper());
    private final LinearLayout cards;
    private final TextView status,plan;
    private WebSocket socket;
    private final PullIndicator pull;
    private final TextView result;
    private AlertDialog confirmation;
    private JSONObject windows,snapshot;
    private boolean submitting,closed;
    private String pendingCredit="",requestId="";
    private long epoch,received,refetched;

    UsagePanel(Ui ui,Pc host,LinearLayout body,Runnable back) {
        this.ui=ui;
        this.host=host;
        LinearLayout top=ui.fill(body,ui.box(true));
        ui.padding(top,6,8);
        top.addView(ui.icon("back","Recent chats",TEXT,back));
        ui.flex(top,ui.label("Usage",19,TEXT,true));
        ui.line(body);
        ScrollView scroll=new ScrollView(ui);
        scroll.setFillViewport(true);
        pull=ui.flex(body,new PullIndicator.Area(ui,scroll,null,()->!submitting,this::connect)).pull;
        LinearLayout content=ui.box(false);
        scroll.addView(content);
        ui.padding(content,20,20);
        LinearLayout account=ui.fill(content,ui.box(true));
        ui.flex(account,ui.label(host.displayName(),14,MUTED,false));
        ui.gap(account,8);
        plan=ui.add(account,ui.label("",14,GREEN,true),WRAP,WRAP,0);
        ui.gap(content,16);
        result=ui.fill(content,ui.label("",14,TEXT,true));
        result.setVisibility(View.GONE);
        cards=ui.fill(content,ui.box(false));
        status=ui.fill(content,ui.label("",14,MUTED,false));
    }

    void close() {
        closed=true;
        pull.finish();
        if(confirmation!=null) confirmation.dismiss();
        disconnect();
    }

    private void disconnect() {
        handler.removeCallbacks(tick);
        handler.removeCallbacks(timeout);
        if(socket!=null) socket.cancel();
        socket=null;
    }

    void connect() {
        closed=false;
        if(submitting) return;
        disconnect();
        cards.removeAllViews();
        handler.postDelayed(timeout,20000);
        plan.setText("");
        status.setText("Checking usage…");
        Request request=new Request.Builder().url("wss://"+host.address+"/usage")
            .header("Authorization","Bearer "+host.token).build();
        socket=LiveSocket.client(host).newWebSocket(request,new WebSocketListener(){
            @Override public void onMessage(WebSocket ws,String text) {
                handler.post(()->{
                    if(socket!=ws) return;
                    JSONObject frame;
                    try { frame=new JSONObject(text); } catch(Exception invalid) { failed(ws);return; }
                    handler.removeCallbacks(timeout);
                    pull.finish();
                    showUsage(frame);
                });
            }
            void failed(WebSocket ws) {
                handler.post(()->{
                    if(socket!=ws) return;
                    failedRead();
                });
            }
            @Override public void onFailure(WebSocket ws,Throwable cause,Response response) {
                LiveSocket.checkPairing(host,response);
                failed(ws);
            }
            @Override public void onClosing(WebSocket ws,int code,String reason) {
                host.socketClosing(code,reason);
                failed(ws);
            }
        });
    }

    void showUsage(JSONObject frame) {
        snapshot=frame;
        String tier=frame.isNull("plan")?"":frame.optString("plan").trim();
        plan.setText(tier.isEmpty()?"Plan unknown":"ChatGPT "+tier);
        windows=frame.optJSONObject("windows");
        epoch=frame.optLong("serverTime");
        received=SystemClock.elapsedRealtime();
        render();
    }

    private final Runnable timeout=this::failedRead;
    private void failedRead() {
        disconnect();
        pull.finish();
        cards.removeAllViews();
        plan.setText("");
        status.setText("Couldn’t update usage. Pull down to retry.");
    }

    private void confirm(String credit,String date) {
        if(submitting || closed || socket==null || confirmation!=null) return;
        confirmation=new AlertDialog.Builder(ui)
            .setTitle("Use one banked reset?")
            .setMessage("Use the reset expiring "+date+" for the Codex account on "+host.displayName()+
                "? This spends one reset and restores eligible limits. This can’t be undone.")
            .setNegativeButton("Cancel",null)
            .setPositiveButton("Use reset",(dialog,which)->submit(credit))
            .setOnDismissListener(dialog->confirmation=null).show();
    }

    private void submit(String credit) {
        if(closed || submitting) return;
        if(socket==null || snapshot.optLong("resetExpiresAt")<=epoch+(SystemClock.elapsedRealtime()-received)/1000 || !credit.equals(snapshot.optString("resetCredit"))) {
            connect();
            return;
        }
        submitting=true;
        disconnect();
        cards.removeAllViews();
        result.setVisibility(View.GONE);
        status.setText("Applying reset…");
        if(!credit.equals(pendingCredit)) {
            pendingCredit=credit;
            requestId=java.util.UUID.randomUUID().toString();
        }
        new Thread(()->{
            String outcome;
            try {
                outcome=host.post("/usage/reset",new JSONObject().put("confirmed",true)
                    .put("credit",credit).put("requestId",requestId)).getString("outcome");
            } catch(Exception e) { outcome="unknown"; }
            String message=switch(outcome) {
                case "reset" -> "Usage limits reset.";
                case "alreadyRedeemed" -> "This reset was already applied.";
                case "noCredit" -> "No banked resets left.";
                case "nothingToReset" -> "No limits are eligible. No reset was used.";
                case "unavailable" -> "Reset unavailable. Check the updated balance.";
                default -> "Couldn’t confirm the reset. Check usage before trying again.";
            };
            handler.post(()->{
                submitting=false;
                if(closed) return;
                result.setText(message);
                result.setVisibility(View.VISIBLE);
                connect();
            });
        },"usage-reset").start();
    }

    private void renderResets(long now) {
        long count=snapshot.optLong("bankedResets",-1);
        if(count<0) return;
        LinearLayout card=ui.fill(cards,ui.box(false));
        card.setBackground(ui.shape(WHITE,20,LINE));
        ui.padding(card,16,18);
        ui.gap(cards,14);
        LinearLayout title=ui.fill(card,ui.box(true));
        ui.flex(title,ui.label("Banked resets",17,TEXT,true));
        title.addView(ui.label(count+" available",15,GREEN,true));
        if(count==0) return;
        String credit=snapshot.optString("resetCredit");
        long expiry=snapshot.optLong("resetExpiresAt");
        ui.gap(card,10);
        if(credit.isEmpty() || expiry<=now) {
            ui.fill(card,ui.label("Reset details unavailable. Pull down to refresh.",14,MUTED,false));
            return;
        }
        String date=java.text.DateFormat.getDateTimeInstance(java.text.DateFormat.MEDIUM,
            java.text.DateFormat.SHORT).format(new java.util.Date(expiry*1000));
        ui.fill(card,ui.label("Next reset expires "+date,14,MUTED,false));
        ui.gap(card,12);
        ui.fill(card,ui.button("Use reset",GREEN,WHITE,()->confirm(credit,date)));
    }

    private final Runnable tick=this::render;
    private void render() {
        handler.removeCallbacks(tick);
        cards.removeAllViews();
        if(windows==null || (windows.length()==0 && !snapshot.has("bankedResets")) || epoch<=0) {
            status.setText("No usage data available for this account.");
            return;
        }
        long now=epoch+(SystemClock.elapsedRealtime()-received)/1000;
        long expired=0;
        boolean hasMarker=false;
        for(String key:new String[]{"fiveHour","weekly"}) {
            JSONObject window=windows.optJSONObject(key);
            if(window==null) continue;
            boolean week=key.equals("weekly");
            String name=week?"Weekly":"5 hours";
            long reset=window.optLong("resetsAt");
            LinearLayout card=ui.fill(cards,ui.box(false));
            card.setBackground(ui.shape(WHITE,20,LINE));
            ui.padding(card,16,18);
            ui.gap(cards,14);
            LinearLayout title=ui.fill(card,ui.box(true));
            ui.flex(title,ui.label(name,17,TEXT,true));
            if(reset>0 && now>=reset) {
                expired=Math.max(expired,reset);
                title.addView(ui.label("Reset pending",14,MUTED,false));
                continue;
            }
            double used=window.optDouble("usedPercent");
            title.addView(ui.label(percent(used)+" used",15,GREEN,true));
            double elapsed=week?elapsed(now,reset,window.optLong("windowDurationMins")):-1;
            ui.gap(card,12);
            ui.add(card,new View(ui) {
                final Paint p=new Paint(Paint.ANTI_ALIAS_FLAG);
                @Override protected void onDraw(Canvas canvas) {
                    float h=getHeight(),w=getWidth(),r=h/4;
                    p.setColor(PALE);
                    canvas.drawRoundRect(0,r,w,h-r,r,r,p);
                    p.setColor(GREEN);
                    canvas.drawRoundRect(0,r,(float)(w*used/100),h-r,r,r,p);
                    if(elapsed>=0) {
                        float x=Math.max(ui.dp(2),Math.min(w-ui.dp(2),(float)(w*elapsed/100)));
                        p.setColor(WHITE);
                        canvas.drawRoundRect(x-ui.dp(2),0,x+ui.dp(2),h,r,r,p);
                        p.setColor(TEXT);
                        canvas.drawRoundRect(x-ui.dp(1),0,x+ui.dp(1),h,r,r,p);
                    }
                }
            },FULL,ui.dp(20),0);
            ui.gap(card,10);
            hasMarker |= elapsed>=0;
            if(elapsed>=0) ui.fill(card,ui.label(percent(elapsed)+" of the week elapsed",14,TEXT,false));
            ui.fill(card,ui.label(reset>0?"Resets in "+countdown(reset-now):"Reset time unavailable",14,MUTED,false));
        }
        if (expired>refetched) {
            refetched=expired;
            connect();
            return;
        }
        renderResets(now);
        status.setText(hasMarker?"The dark marker shows elapsed time.":"");
        handler.postDelayed(tick,15000);
    }

    static double elapsed(long now,long reset,long minutes) {
        if(minutes<=0 || reset<=0 || now>=reset) return -1;
        return Math.max(0,100-100.0*(reset-now)/(minutes*60.0));
    }
    static String percent(double value) {
        return Math.round(value)+"%";
    }
    static String countdown(long seconds) {
        long mins=(seconds+59)/60;
        return (mins>=1440?mins/1440+"d ":"")+(mins>=60?(mins/60)%24+"h ":"")+mins%60+"m";
    }
}
