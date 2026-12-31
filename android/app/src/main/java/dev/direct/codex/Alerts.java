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
    // Activity and socket callbacks both run on the main thread.
    static int visibleActivities;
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
    // Only replies seen before their completion metadata need temporary storage.
    private static LinkedHashSet<String> pending(SharedPreferences store,String k) {
        LinkedHashSet<String> ids=new LinkedHashSet<>(Arrays.asList(store.getString("pending/"+k,"").split(",")));
        ids.remove("");
        return ids;
    }

    private static void savePending(SharedPreferences.Editor edit,String k,LinkedHashSet<String> ids) {
        while (ids.size()>64) ids.remove(ids.iterator().next());
        if (ids.isEmpty()) edit.remove("pending/"+k);
        else edit.putString("pending/"+k,String.join(",",ids));
    }

    static boolean notificationRead(Context context,String host,String id,String turn) {
        SharedPreferences store=latest(context);
        String k=host+"/"+id;
        return turn.equals(store.getString(k,null)) ? store.getBoolean("read/"+k,false) : pending(store,k).contains(turn);
    }

    // Notification dismissal and delivery history never change phone read state.
    static final long DAY_MS=24L*60*60*1000;
    private static final long DELIVERY_MS=60L*60*1000;

    static SharedPreferences latest(Context c) {
        return c.getSharedPreferences("latestCompletion.v1",MODE_PRIVATE);
    }

    // Use the PC clock even for old chats first encountered on a later page.
    static void recordPairing(Context c,Pc pc) {
        SharedPreferences store=latest(c);
        String key="paired/"+key(pc);
        if (!store.contains(key)) store.edit().putLong(key,pc.pairedAt).apply();
    }

    // All observations and visibility callbacks run on the main thread. A missing
    // completion (e.g. the next turn is active) never clears an observed reply.
    static void observe(Context c,String host,JSONObject row) {
        String id=row.optString("id"), turn=row.optString("completion");
        long at=row.optLong("completedAt");
        if (id.isEmpty()) return;
        String k=host+"/"+id;
        SharedPreferences store=latest(c);
        String prior=store.getString(k,"");
        // Repair only the matching cached dot for inherited history or a silent automation.
        if (!prior.isEmpty() && !store.getBoolean("read/"+k,false) && (startedLater(id,prior) || prior.equals(row.optString("silentTurn"))))
            store.edit().putBoolean("read/"+k,true).apply();
        if (turn.isEmpty() || at<=0) return;
        long previous=store.getLong("at/"+k,0);
        // Completion times are in seconds. Only use an ordered timestamp for ties.
        boolean newer=at>previous || (at==previous && startedLater(turn,prior));
        SharedPreferences legacy=c.getSharedPreferences("viewed.v1",MODE_PRIVATE);
        boolean migrate=legacy.contains(k) || legacy.contains("recent/"+k) || legacy.contains("drawn/"+k);
        if (turn.equals(prior) && !migrate) return;
        LinkedHashSet<String> ids=pending(store,k);
        if (migrate) {
            for (String name:Arrays.asList("recent/"+k,"drawn/"+k,k))
                ids.addAll(Arrays.asList(legacy.getString(name,"").split(",")));
            ids.remove("");
        }
        boolean seen=ids.remove(turn);
        if (!newer && !seen && !migrate) return;
        SharedPreferences.Editor edit=store.edit();
        if (newer && !turn.equals(prior)) {
            boolean history=at<=store.getLong("paired/"+host,0) || startedLater(id,turn);
            edit.putString(k,turn).putLong("at/"+k,at).putBoolean("read/"+k,seen || history);
        } else if ((turn.equals(prior) && seen) || ids.remove(prior)) {
            edit.putBoolean("read/"+k,true);
        }
        String current=newer ? turn : prior;
        ids.removeIf(idSeen -> idSeen.equals(prior) || startedLater(current,idSeen));
        savePending(edit,k,ids);
        edit.apply();
        if (migrate) legacy.edit().remove(k).remove("recent/"+k).remove("drawn/"+k).apply();
    }

    private static boolean startedLater(String turn,String prior) {
        if (turn.length()!=36 || prior.length()!=36) return false;
        try {
            UUID a=UUID.fromString(turn), b=UUID.fromString(prior);
            return a.version()==7 && b.version()==7 &&
                (a.getMostSignificantBits()>>>16)>(b.getMostSignificantBits()>>>16);
        } catch (IllegalArgumentException e) { return false; }
    }

    static boolean canNotify(Context context,String host,JSONObject row,long serverNowMs) {
        String k=host+"/"+row.optString("id");
        return row.optString("completion").equals(latest(context).getString(k,null))
            && unreadMillis(context,k,serverNowMs,DELIVERY_MS)>0;
    }

    static long unreadMillis(Context context,String host,JSONObject row,long serverNowMs) {
        return unreadMillis(context,host+"/"+row.optString("id"),serverNowMs,DAY_MS);
    }

    private static long unreadMillis(Context context,String k,long serverNowMs,long windowMs) {
        SharedPreferences store=latest(context);
        long completed=store.getLong("at/"+k,0);
        if (completed<=0 || store.getBoolean("read/"+k,false)) return 0;
        long age=Math.max(0,serverNowMs-completed*1000L);
        return Math.max(0,windowMs-age);
    }

    static void replySeen(Context context,Pc pc,String id,String turn) {
        if (turn.isEmpty()) return;
        String k=key(pc)+"/"+id;
        SharedPreferences store=latest(context);
        String current=store.getString(k,"");
        if (turn.equals(current)) {
            if (!store.getBoolean("read/"+k,false)) store.edit().putBoolean("read/"+k,true).apply();
        } else if (!startedLater(current,turn)) {
            LinkedHashSet<String> ids=pending(store,k);
            if (ids.add(turn)) {
                SharedPreferences.Editor edit=store.edit();
                savePending(edit,k,ids);
                edit.apply();
            }
        }
        if (turn.equals(prefs(context).getString(k,null)))
            context.getSystemService(NotificationManager.class).cancel(id,2);
    }

    // Delivery deduplication is independent of read status and Android dismissal.
    private static String remember(SharedPreferences store,String key,String turn) {
        ArrayList<String> recent=new ArrayList<>(Arrays.asList(store.getString("recent/"+key,"").split(",")));
        recent.remove("");
        recent.remove(turn);
        recent.add(turn);
        if (recent.size()>8) recent.remove(0);
        return String.join(",",recent);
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
        startForeground(1,new Notification.Builder(this,WATCH)
            .setSmallIcon(R.drawable.notify).setContentTitle("CoDirex")
            .setContentText("Watching for replies and requests").setOngoing(true)
            .setContentIntent(settingsIntent(this)).build());
    }

    static PendingIntent settingsIntent(Context context) {
        Intent settings=new Intent(context,MainActivity.class).putExtra("settings",true)
            .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP|Intent.FLAG_ACTIVITY_SINGLE_TOP);
        return PendingIntent.getActivity(context,1,settings,PendingIntent.FLAG_IMMUTABLE);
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
            if (pc==null || pc.tavern || !pc.hasCertificate()) { stopSelf(); return; }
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
            observe(this,host,event);
            boolean silent=muted(this,event.optLong("completedAt"),now);
            long receivedAt=SystemClock.elapsedRealtime();
            int epoch=generation;
            main.postDelayed(()->{
                if (!closed && epoch==generation && enabled(this))
                    notifyTurn(host,id,turn,event,silent,now*1000L+SystemClock.elapsedRealtime()-receivedAt);
            },1000);
            return;
        }
        JSONArray rows=page.getJSONArray("data");
        Map<String,String> next=new HashMap<>();
        for(int n=0;n<rows.length();n++) {
            if(closed || !enabled(this)) return;
            JSONObject row=rows.getJSONObject(n);
            String id=row.getString("id"),turn=row.optString("completion"),k=host+"/"+id;
            if(row.has("status")) updateRequest(this,completionChannel,host,id,row,visibleActivities>0);
            observe(this,host,row);
            if(!canNotify(this,host,row,now*1000L)) continue;
            if(row.optLong("completedAt")<=baseline || turn.equals(store.getString(k,null))) continue;
            // A queued follow-up can take over immediately after completion.
            next.put(id,turn);
            if(!turn.equals(candidates.get(id)))continue;
            notifyTurn(host,id,turn,row,muted(this,row.optLong("completedAt"),now),now*1000L);
        }
        candidates.clear(); candidates.putAll(next);
    }

    static void updateRequest(Context context,String completionChannel,String host,String id,JSONObject row,boolean visible) {
        NotificationManager manager=context.getSystemService(NotificationManager.class);
        String mode=ChatState.mode(row), k=host+"/"+id, key="request/"+k;
        SharedPreferences store=prefs(context);
        if (!ChatState.pending(mode)) {
            if (store.contains(key)) {
                manager.cancel(k,3);
                store.edit().remove(key).remove(key+"/mode").apply();
            }
            return;
        }
        Set<String> previous=store.getStringSet(key,Collections.emptySet());
        Set<String> current=new HashSet<>();
        JSONArray ids=row.optJSONArray("inputKeys");
        if (ids!=null) for(int i=0;i<ids.length();i++) current.add(ids.optString(i));
        // Flags can arrive before the form, or linger briefly after a response.
        if (current.isEmpty()) current.add("flag");
        if (previous.equals(current) && mode.equals(store.getString(key+"/mode",""))) return;
        boolean fresh=previous.isEmpty() || (!current.contains("flag") && !previous.contains("flag")
                && !previous.containsAll(current));
        store.edit().putStringSet(key,current).putString(key+"/mode",mode).apply();
        boolean post=fresh && !visible && pausedUntil(context)==0 && manager.areNotificationsEnabled();
        if (!post) {
            // Update a remaining request silently, without reviving a dismissed alert.
            boolean active=false;
            for (android.service.notification.StatusBarNotification n:manager.getActiveNotifications())
                if (n.getId()==3 && k.equals(n.getTag())) { active=true; break; }
            if (!active) return;
        }
        manager.notify(k,3,chatNotification(context,completionChannel,host,id,k,row,ChatState.status(mode),!post));
    }

    private void notifyTurn(String host,String id,String turn,JSONObject row,boolean silent,long serverNowMs) {
        if (!canNotify(this,host,row,serverNowMs) || !manager.areNotificationsEnabled()) return;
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
        return chatNotification(context,channel,host,id,k,row,"Chat completed",false);
    }

    private static Notification chatNotification(Context context,String channel,String host,String id,String k,
                                                 JSONObject row,String title,boolean onlyOnce) {
        Intent intent=new Intent(context,MainActivity.class).setAction(k)
            .putExtra("computer",host).putExtra("thread",id)
            .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP|Intent.FLAG_ACTIVITY_SINGLE_TOP);
        return new Notification.Builder(context,channel)
            .setCategory(Notification.CATEGORY_MESSAGE)
            .setSmallIcon(R.drawable.notify).setContentTitle(title).setOnlyAlertOnce(onlyOnce)
            .setContentText(row.optString("title","Open the latest reply"))
            .setVisibility(completionVisibility(context))
            .setAutoCancel(true)
            .setContentIntent(PendingIntent.getActivity(context,2,intent,
                PendingIntent.FLAG_UPDATE_CURRENT|PendingIntent.FLAG_IMMUTABLE)).build();
    }
}
