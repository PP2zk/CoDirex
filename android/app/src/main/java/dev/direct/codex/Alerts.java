package dev.direct.codex;

import android.app.*;
import android.content.*;
import android.os.*;
import org.json.*;
import java.util.*;
import okhttp3.OkHttpClient;
import okhttp3.Request;
import okhttp3.Response;
import okhttp3.WebSocket;
import okhttp3.WebSocketListener;

public final class Alerts extends Service {
    static final String WATCH="connection",LEGACY="completions", DONE="completions.high";
    static SharedPreferences prefs(Context context) {return context.getSharedPreferences("completion.v1",MODE_PRIVATE);}
    static String key(Pc pc) {
        try {
            return Base64.getUrlEncoder().withoutPadding().encodeToString(
                java.security.MessageDigest.getInstance("SHA-256").digest(pc.token.getBytes(java.nio.charset.StandardCharsets.UTF_8)));
        } catch(Exception e){throw new IllegalStateException(e);}
    }
    static boolean enabled(Context c){return prefs(c).getBoolean("enabled",false);}
    static long pausedUntil(Context c) {
        long until=prefs(c).getLong("pauseUntil",0);
        return until>System.currentTimeMillis()?until:0;
    }
    static void pause(Context c,boolean on) {
        long now=System.currentTimeMillis();
        SharedPreferences.Editor edit=prefs(c).edit();
        if(on)edit.putLong("pauseFrom",now).putLong("pauseUntil",now+3600000L);
        else edit.putLong("pauseUntil",now);
        edit.apply();
    }
    static boolean muted(Context c,long completedAt,long serverTime) {
        SharedPreferences store=prefs(c);
        long until=store.getLong("pauseUntil",0), now=System.currentTimeMillis();
        if(now<until)return true;
        // Map server seconds to phone time for completions recovered after reconnect.
        long at=now+(completedAt-serverTime)*1000L;
        return until>0 && completedAt>0 && at>=store.getLong("pauseFrom",0) && at<until;
    }
    private static int generation;
    static void setPreference(Context c,boolean on) {
        generation++;
        prefs(c).edit().clear().putBoolean("enabled",on).apply();
        c.stopService(new Intent(c,Alerts.class));
        c.getSystemService(NotificationManager.class).cancelAll();
    }
    static void switched(Context c) {
        // Keep per-host baselines and read history. Drop stale callbacks and alerts.
        generation++;
        c.getSystemService(NotificationManager.class).cancelAll();
        if (enabled(c)) {
            try { configure(c,true); }
            catch (IllegalStateException background) { c.stopService(new Intent(c,Alerts.class)); }
        }
    }
    static void disconnect(Context c) {setPreference(c,enabled(c));}
    static void configure(Context c,boolean on) {
        if (!on) {setPreference(c,false); return;}
        prefs(c).edit().putBoolean("enabled",true).apply();
        c.startForegroundService(new Intent(c,Alerts.class));
    }
    static boolean viewed(Context context,String host,String id,String turn) {
        SharedPreferences store=context.getSharedPreferences("viewed.v1",MODE_PRIVATE);
        String k=host+"/"+id;
        return turn.equals(store.getString(k,null)) || Arrays.asList(store.getString("recent/"+k,"").split(",")).contains(turn);
    }
    // Notification reads follow each drawn reply, independently of the shared head receipt.
    static boolean notificationRead(Context context,String host,String id,String turn) {
        if (viewed(context,host,id,turn)) return true;
        SharedPreferences store=context.getSharedPreferences("viewed.v1",MODE_PRIVATE);
        return Arrays.asList(store.getString("drawn/"+host+"/"+id,"").split(",")).contains(turn);
    }

    static void replySeen(Context context,Pc pc,String id,String turn) {
        if (turn.isEmpty()) return;
        String host=key(pc), k=host+"/"+id;
        SharedPreferences store=context.getSharedPreferences("viewed.v1",MODE_PRIVATE);
        if (!notificationRead(context,host,id,turn))
            store.edit().putString("drawn/"+k,remember(store,"drawn/"+k,turn,64)).apply();
        cancelMatching(context,k,id,turn);
    }

    static void markViewed(Context context,Pc pc,String id,String turn) {
        // Rapid queued turns can both be viewed before the first notification timer runs.
        SharedPreferences store=context.getSharedPreferences("viewed.v1",MODE_PRIVATE);
        String k=key(pc)+"/"+id;
        String previous=store.getString(k,null);
        if (previous!=null && !turn.equals(previous))
            store.edit().putString(k,turn).putString("recent/"+k,remember(store,k,previous)).apply();
        else store.edit().putString(k,turn).apply();
        cancelMatching(context,k,id,turn);
    }
    private static String remember(SharedPreferences store,String key,String turn) {
        return remember(store,"recent/"+key,turn,8);
    }
    private static String remember(SharedPreferences store,String key,String turn,int limit) {
        ArrayList<String> recent=new ArrayList<>(Arrays.asList(store.getString(key,"").split(",")));
        recent.remove("");
        recent.remove(turn);
        recent.add(turn);
        if (recent.size()>limit) recent.remove(0);
        return String.join(",",recent);
    }

    private static void cancelMatching(Context context,String key,String id,String turn) {
        // One notification slot per chat. Its owner is written by notifyTurn on this same main thread.
        if (turn.equals(prefs(context).getString(key,null)))
            context.getSystemService(NotificationManager.class).cancel(id,2);
    }

    private int session;
    private NotificationManager manager;
    private String completionChannel;
    private final Handler main=new Handler(Looper.getMainLooper());
    private RouteWatch routes;
    private WebSocket socket;
    private String endpoint;
    private int delay=1;
    private final Runnable retry=this::connect;

    // Keep the installation default across notification history resets and upgrades.
    private static SharedPreferences defaults(Context c) {
        return c.getSharedPreferences("notification.defaults",MODE_PRIVATE);
    }
    private static int completionVisibility(Context c) {
        return defaults(c).getBoolean("showTitle",false)?Notification.VISIBILITY_PUBLIC:Notification.VISIBILITY_PRIVATE;
    }
    static String channels(Context context) {
        NotificationManager manager=context.getSystemService(NotificationManager.class);
        manager.createNotificationChannel(new NotificationChannel(WATCH,"PC connection",NotificationManager.IMPORTANCE_LOW));
        // Android freezes importance on first creation. Keep user-configured channels.
        NotificationChannel old=manager.getNotificationChannel(LEGACY);
        NotificationChannel current=manager.getNotificationChannel(DONE);
        if (old==null && current==null && !defaults(context).contains("showTitle"))
            defaults(context).edit().putBoolean("showTitle",true).apply();
        if (old!=null && current==null &&
            (old.getImportance()!=NotificationManager.IMPORTANCE_DEFAULT ||
             (Build.VERSION.SDK_INT>=29 && old.hasUserSetImportance()) ||
             !Objects.equals(old.getSound(),android.provider.Settings.System.DEFAULT_NOTIFICATION_URI) ||
             old.shouldVibrate() || old.shouldShowLights() || !old.canShowBadge())) return LEGACY;
        if (current==null) {
            NotificationChannel channel=new NotificationChannel(DONE,"Completed chats",NotificationManager.IMPORTANCE_HIGH);
            channel.setSound(null,null);
            channel.enableVibration(false);
            manager.createNotificationChannel(channel);
        }
        if (old!=null) manager.deleteNotificationChannel(LEGACY);
        return DONE;
    }
    private final Map<String,String> candidates=new HashMap<>();
    private volatile boolean closed;
    @Override public IBinder onBind(Intent intent){return null;}
    @Override public void onCreate() {
        super.onCreate();
        manager=getSystemService(NotificationManager.class);
        completionChannel=channels(this);
        routes=new RouteWatch(this,main,this::retryNow);
        Intent settings=new Intent(this,MainActivity.class).putExtra("settings",true);
        startForeground(1,new Notification.Builder(this,WATCH)
            .setSmallIcon(R.drawable.notify).setContentTitle("CoDirex")
            .setContentText("Checking for completed chats").setOngoing(true)
            .setContentIntent(PendingIntent.getActivity(this,1,settings,PendingIntent.FLAG_IMMUTABLE)).build());
    }

    @Override public int onStartCommand(Intent i,int flags,int startId) {
        if (i!=null && i.getBooleanExtra("retry",false)) retryNow();
        else connect();
        return START_STICKY;
    }

    @Override public void onDestroy() {
        closed=true;
        routes.close();
        main.removeCallbacks(retry);
        if (socket!=null) socket.cancel();
        socket=null;
        super.onDestroy();
    }

    private void retryNow() {
        if (closed) return;
        WebSocket previous=socket;
        socket=null;
        if (previous!=null) previous.cancel();
        delay=1;
        connect();
    }

    private void reconnect() {
        if (closed || !enabled(this)) return;
        main.removeCallbacks(retry);
        main.postDelayed(retry,delay*1000L);
        delay=Math.min(60,delay*2);
    }

    // Serialize callbacks with disable, read and endpoint changes on the main thread.
    private void connect() {
        main.removeCallbacks(retry);
        if (closed || !enabled(this) || !manager.areNotificationsEnabled()) { stopSelf(); return; }
        try {
            Pc pc=new Vault(this).load();
            if (pc==null || !pc.hasCertificate()) { stopSelf(); return; }
            String host=key(pc);
            String target=host+"@"+pc.address;
            if (socket!=null && target.equals(endpoint) && session==generation) return;
            session=generation;
            if (socket!=null) socket.cancel();
            socket=null;
            endpoint=target;
            candidates.clear();
            OkHttpClient client=LiveSocket.client(pc);
            Request request=new Request.Builder().url("wss://"+pc.address+"/notifications")
                .header("Authorization","Bearer "+pc.token)
                .header("X-CoDirex-Turn-Events","1")
                .header("X-CoDirex-Notify-Since",Long.toString(prefs(this).getLong("device/"+host,0)))
                .build();
            socket=client.newWebSocket(request,new WebSocketListener() {
                @Override public void onMessage(WebSocket ws,String text) {
                    main.post(()->{
                        if (socket!=ws || closed || session!=generation || !enabled(Alerts.this)) return;
                        try {
                            receive(host,new JSONObject(text));
                            delay=1;
                        } catch(Exception ex) { ws.cancel(); disconnected(ws); }
                    });
                }
                private void disconnected(WebSocket ws) {
                    main.post(()->{
                        if (socket!=ws) return;
                        socket=null;
                        reconnect();
                    });
                }
                @Override public void onFailure(WebSocket ws,Throwable error,Response response) {
                    LiveSocket.checkPairing(pc,response);
                    disconnected(ws);
                }
                @Override public void onClosing(WebSocket ws,int code,String reason) {
                    pc.socketClosing(code,reason);
                    ws.close(1000,null);
                    disconnected(ws);
                }
                @Override public void onClosed(WebSocket ws,int code,String reason) { disconnected(ws); }
            });
        } catch(Exception e) { reconnect(); }
    }

    private void receive(String host,JSONObject page) throws JSONException {
        long now=page.optLong("serverTime");
        if(now<=0) return;
        SharedPreferences store=prefs(this);
        long baseline=page.optLong("notifySince");
        if (baseline>0) {
            // Keep the first server cutoff across reconnects, independent of shared blue dots.
            if (store.getLong("device/"+host,0)!=baseline)
                store.edit().putLong("device/"+host,baseline).apply();
        } else baseline=store.getLong(host,0);
        if(baseline==0) {
            store.edit().putLong(host,now).apply();
            return;
        }
        JSONObject event=page.optJSONObject("turnCompleted");
        if (event!=null) {
            // Give the foreground chat a frame to draw before notifying. This
            // event was observed after subscription even at second precision.
            String id=event.getString("id"), turn=event.getString("completion");
            boolean silent=muted(this,event.optLong("completedAt"),now);
            int epoch=generation;
            main.postDelayed(()->{
                if (!closed && epoch==generation && enabled(this))
                    notifyTurn(host,id,turn,event,silent);
            },1000);
            return;
        }
        JSONArray rows=page.getJSONArray("data");
        Map<String,String> next=new HashMap<>();
        for(int n=0;n<rows.length();n++) {
            if(closed || !enabled(this)) return;
            JSONObject row=rows.getJSONObject(n);
            String id=row.getString("id"),turn=row.optString("completion"),k=host+"/"+id;
            if(turn.isEmpty() || notificationRead(this,host,id,turn)) continue;
            if(row.optLong("completedAt")<=baseline || turn.equals(store.getString(k,null))) continue;
            // A queued follow-up can take over immediately after completion.
            next.put(id,turn);
            if(!turn.equals(candidates.get(id)))continue;
            notifyTurn(host,id,turn,row,muted(this,row.optLong("completedAt"),now));
        }
        candidates.clear(); candidates.putAll(next);
    }

    private void notifyTurn(String host,String id,String turn,JSONObject row,boolean silent) {
        if (turn.isEmpty() || notificationRead(this,host,id,turn) || !manager.areNotificationsEnabled()) return;
        SharedPreferences store=prefs(this);
        String k=host+"/"+id;
        // An older event can race a newer snapshot for the same chat.
        if (turn.equals(store.getString(k,null))) return;
        long at=row.optLong("completedAt");
        if (at>0 && at<store.getLong("time/"+k,0)) return;
        if (Arrays.asList(store.getString("recent/"+k,"").split(",")).contains(turn)) return;
        if(!silent && pausedUntil(this)==0)postCompletion(host,id,k,row);
        store.edit().putString(k,turn).putString("recent/"+k,remember(store,k,turn))
            .putLong("time/"+k,Math.max(at,store.getLong("time/"+k,0))).apply();
    }

    private void postCompletion(String host,String id,String k,JSONObject row) {
        manager.notify(id,2,completionNotification(this,completionChannel,host,id,k,row));
    }

    static Notification completionNotification(Context context,String channel,String host,String id,String k,JSONObject row) {
        Intent intent=new Intent(context,MainActivity.class).setAction(k)
            .putExtra("computer",host).putExtra("thread",id)
            .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP|Intent.FLAG_ACTIVITY_SINGLE_TOP);
        return new Notification.Builder(context,channel)
            .setCategory(Notification.CATEGORY_MESSAGE)
            .setSmallIcon(R.drawable.notify).setContentTitle("Chat completed")
            .setContentText(row.optString("title","Open the latest reply"))
            .setVisibility(completionVisibility(context))
            .setAutoCancel(true)
            .setContentIntent(PendingIntent.getActivity(context,2,intent,
                PendingIntent.FLAG_UPDATE_CURRENT|PendingIntent.FLAG_IMMUTABLE)).build();
    }
}
