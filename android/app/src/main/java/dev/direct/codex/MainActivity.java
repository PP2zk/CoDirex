package dev.direct.codex;

import android.app.AlertDialog;
import android.content.Intent;
import android.net.Uri;
import android.provider.MediaStore;
import android.graphics.*;
import android.os.*;
import android.text.*;
import android.util.TypedValue;
import android.view.*;
import android.view.inputmethod.EditorInfo;
import android.widget.*;

import java.util.*;
import java.util.concurrent.*;
import java.util.function.Consumer;
import javax.net.ssl.SSLException;
import org.json.*;

public final class MainActivity extends Ui {
    static void composerHint(EditText field,String prompt) {
        if (prompt.contentEquals(field.getHint())) return;
        field.setHint(prompt);
        // Android can retain the taller hint layout when only the hint changes.
        field.requestLayout();
    }

    private final Handler main = new Handler(Looper.getMainLooper());
    private final Thumbnails thumbnails=new Thumbnails();
    private final ExecutorService network = Executors.newFixedThreadPool(3);
    private static final class Workspace {
        final Map<String,String> sentFromHead=new HashMap<>();
        final Map<String,String> providers=new HashMap<>();
        final Map<String,ModelPicker.Choice> settings=new HashMap<>();
        final Map<String,LinkedHashMap<String,PendingMessage>> pendingMessages=new HashMap<>();
        final Map<String,ArrayList<Attachment>> selections=new HashMap<>();
    }
    private final Map<String,Workspace> workspaces=new HashMap<>();
    private Workspace workspace=new Workspace();
    private Map<String,String> drafts;
    private Map<String,String> overrideProviders=workspace.providers;
    private Map<String,ModelPicker.Choice> turnSettings=workspace.settings;
    private Map<String,ArrayList<Attachment>> selections=workspace.selections;
    private Chat picking;
    private EditFiles pickingEdit;
    private Chat microphoneRequest;
    private Dictation dictation;
    private void cancelDictation() {
        microphoneRequest=null;
        if(dictation!=null) {dictation.cancel();dictation=null;}
    }
    @Override protected void onActivityResult(int code,int result,Intent data) {
        super.onActivityResult(code,result,data);
        if (documents.result(code,result,data) || code!=41) return;
        Chat chat=picking; picking=null;
        EditFiles queue=pickingEdit; pickingEdit=null;
        if(queue!=null && !queue.active()) return;
        if (chat==null || chat!=current || result!=RESULT_OK || data==null) return;
        List<Uri> uris=new ArrayList<>();
        if (data.getClipData()!=null) {
            for(int i=0;i<data.getClipData().getItemCount();i++) uris.add(data.getClipData().getItemAt(i).getUri());
        } else uris.add(data.getData());
        if ((queue==null?chat.files.size():queue.count())+uris.size()>4) {toast("Select up to four files.");return;}
        chat.reading=true; chat.buttons();
        if(queue!=null) queue.render();
        network.execute(()->{
            List<Attachment> chosen=new ArrayList<>();
            try {
                for(Uri uri:uris) chosen.add(new Attachment(getContentResolver(),uri));
            } catch(Exception e) { chosen.clear(); }
            main.post(()->{
                chat.reading=false;
                if (current!=chat) return;
                if (chosen.isEmpty()) toast("Could not open the selection.");
                if(queue!=null) {
                    if(queue.active()) {
                        queue.added.addAll(chosen);
                        queue.render();
                    }
                } else {
                    chat.files.addAll(chosen);
                    chat.showFiles();
                }
                chat.buttons();
            });
        });
    }
    private Vault vault;
    private final android.content.SharedPreferences.OnSharedPreferenceChangeListener pairingChanges=(prefs,key)->{
        if ("data".equals(key)) main.post(this::reconcilePairing);
    };

    private void reconcilePairing() {
        if (current==null || pc==null) return;
        try {
            List<Pc> saved=vault.all();
            Set<String> valid=new HashSet<>();
            for(Pc host:saved) valid.add(Alerts.key(host));
            workspaces.keySet().retainAll(valid);
            if (!valid.contains(Alerts.key(pc))) {
                activate(saved.isEmpty()?null:saved.get(0),true);
                toast("This computer unpaired your phone.");
            }
        } catch(Exception e) { toast("Couldn’t load saved computers."); }
    }

    private void activate(Pc next,boolean removed) {
        activate(next,removed,null);
    }

    private void activate(Pc next,boolean removed,Connect keepSettings) {
        if (pc!=null && !Vault.same(pc,next)) {
            if (removed) workspaces.remove(Alerts.key(pc));
            else workspaces.put(Alerts.key(pc),workspace);
            workspace=next==null?new Workspace():workspaces.getOrDefault(Alerts.key(next),new Workspace());
            overrideProviders=workspace.providers;
            turnSettings=workspace.settings;
            selections=workspace.selections;
            documents.clear();
            thumbnails.clear();
            picking=null; pickingEdit=null;
            if (!removed) Alerts.switched(this);
        }
        pc=next;
        drafts=Drafts.forComputer(pc);
        threads=pc==null?null:new Threads();
        if (pc==null) { show(new Connect()); return; }
        if (keepSettings==null) show(pc.tavern?new Tavern():threads);
        else {
            keepSettings.listOpen=false;
            keepSettings.renderComputers();
        }
        restoreNotifications();
    }

    private Pc pc;
    private boolean foreground, resumed;
    private Screen current;

    // Observe taps without consuming the list's scroll or native selection gestures.
    private GestureDetector dismissIme;
    private GestureDetector createTapDetector() {
        return new GestureDetector(this,
        new GestureDetector.SimpleOnGestureListener() {
            @Override public boolean onSingleTapUp(MotionEvent event) {
                if (current instanceof Chat chat) {
                    if (dictation!=null && dictation.active()) return false;
                    Rect bounds = new Rect();
                    if (chat.mic.getGlobalVisibleRect(bounds) && bounds.contains((int)event.getRawX(),(int)event.getRawY())) return false;
                    if (chat.editor!=null && chat.editor.getGlobalVisibleRect(bounds)
                            && bounds.contains((int)event.getRawX(),(int)event.getRawY())) return false;
                    if (chat.composer.getGlobalVisibleRect(bounds) && event.getRawY() < bounds.top) {
                        hideKeyboard();
                        chat.draft.clearFocus();
                    }
                }
                return false;
            }
        });
    }

    @Override public boolean dispatchTouchEvent(MotionEvent event) {
        if (current instanceof Chat) dismissIme.onTouchEvent(event);
        return super.dispatchTouchEvent(event);
    }
    private Threads threads;

    @Override public void onCreate(Bundle state) {
        super.onCreate(state);

        dismissIme = createTapDetector();
        root = box(false);
        root.setBackgroundColor(BG);
        setContentView(root);
        if (Build.VERSION.SDK_INT >= 30) {
            getWindow().setDecorFitsSystemWindows(false);
            root.setOnApplyWindowInsetsListener((v,insets) -> {
                android.graphics.Insets i = insets.getInsets(WindowInsets.Type.systemBars() |
                    WindowInsets.Type.displayCutout() | WindowInsets.Type.ime());
                v.setPadding(i.left,i.top,i.right,i.bottom);
                return WindowInsets.CONSUMED;
            });
        }
        if (Build.VERSION.SDK_INT >= 33) getOnBackInvokedDispatcher().registerOnBackInvokedCallback(0,this::back);
        vault = new Vault(this);
        vault.observe(pairingChanges,true);
        try { pc = vault.load(); }
        catch (Exception ex) { toast("Couldn’t read the saved connection. Pair again."); }
        drafts=Drafts.forComputer(pc);
        if (pc == null) show(new Connect());
        else {
            home();
            if (state==null) route(getIntent());
            else if (!pc.tavern && Alerts.key(pc).equals(state.getString("host"))) {
                String id=state.getString("chat");
                if ("newChat".equals(id)) show(new NewChat());
                else if (id!=null) openThread(id);
            }
        }
    }

    @Override protected void onSaveInstanceState(Bundle state) {
        super.onSaveInstanceState(state);
        if (current instanceof Chat chat) {
            state.putString("host",Alerts.key(pc));
            state.putString("chat",chat.id);
        }
    }

    @Override protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        route(intent);
    }
    void route(Intent intent) {
        if (pc==null || intent==null || (intent.getFlags() & Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY)!=0) return;
        if (current instanceof Chat chat && chat.id.equals(intent.getStringExtra("thread"))
                && Alerts.key(pc).equals(intent.getStringExtra("computer"))) return;
        if ((current instanceof Chat c && c.sending) || (current instanceof Tavern t && t.writing)) {toast("Wait for the pending message.");return;}
        if (intent.getBooleanExtra("settings",false)) {show(new Connect());return;}
        String id=intent.getStringExtra("thread");
        if (pc.tavern || id==null || !Alerts.key(pc).equals(intent.getStringExtra("computer"))) return;
        openThread(id);
    }
    private void openThread(String id) {
        try {
            UUID.fromString(id);
            show(new Chat(new JSONObject().put("id",id).put("title","Loading…")));
        } catch(Exception ignored) {toast("Could not open this conversation.");}
    }
    private boolean openSettingsPage(Intent intent) {
        try {
            startActivity(intent);
            return true;
        } catch (android.content.ActivityNotFoundException | SecurityException unavailable) {
            return false;
        }
    }

    private boolean xiaomiBatterySettings() {
        return "Xiaomi".equalsIgnoreCase(Build.MANUFACTURER) || "Xiaomi".equalsIgnoreCase(Build.BRAND)
            || "Redmi".equalsIgnoreCase(Build.BRAND) || "POCO".equalsIgnoreCase(Build.BRAND);
    }

    void batterySettings(boolean xiaomi) {
        Uri app=Uri.fromParts("package",getPackageName(),null);
        // HyperOS handles this action in Battery details. Android's usage page controls a separate switch.
        Intent detail=xiaomi
            ?new Intent(android.provider.Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS,app)
                .setPackage("com.miui.securitycenter")
            :new Intent("android.settings.VIEW_ADVANCED_POWER_USAGE_DETAIL",app);
        if (openSettingsPage(detail)) return;
        if (!openSettingsPage(new Intent(android.provider.Settings.ACTION_APPLICATION_DETAILS_SETTINGS,app)))
            toast(xiaomi?"Open Settings › Apps › CoDirex › Power.":"Open Settings › Apps › CoDirex › Battery.");
    }

    private Intent autostartPage() {
        return new Intent("miui.intent.action.OP_AUTO_START").setPackage("com.miui.securitycenter");
    }

    private void autostartSettings() {
        if (!openSettingsPage(autostartPage()))
            toast("Open Settings › Apps › Permissions › Background autostart.");
    }

    void notificationChannel(boolean completion) {
        String done=Alerts.channels(this);
        try {
            startActivity(new Intent(android.provider.Settings.ACTION_CHANNEL_NOTIFICATION_SETTINGS)
                .putExtra(android.provider.Settings.EXTRA_APP_PACKAGE,getPackageName())
                .putExtra(android.provider.Settings.EXTRA_CHANNEL_ID,completion?done:Alerts.WATCH));
        } catch (android.content.ActivityNotFoundException ex) {
            startActivity(new Intent(android.provider.Settings.ACTION_APP_NOTIFICATION_SETTINGS)
                .putExtra(android.provider.Settings.EXTRA_APP_PACKAGE,getPackageName()));
        }
    }

    void alerts(boolean on) {
        if (on && Build.VERSION.SDK_INT>=33 && checkSelfPermission(android.Manifest.permission.POST_NOTIFICATIONS)!=0) {
            requestPermissions(new String[]{android.Manifest.permission.POST_NOTIFICATIONS},42);
            return;
        }
        if (pc==null) Alerts.setPreference(this,on);
        else Alerts.configure(this,on);
        if (current instanceof Connect c) c.refreshAlerts();
    }
    private void chooseDictation(Pc host,Consumer<Boolean> select) {
        Boolean choice=vault.chatGPTDictation(host);
        String currentChoice=choice==null?"":"Current: "+(choice?"ChatGPT":"Local")+"\n\n";
        new AlertDialog.Builder(this).setTitle("Dictation  ·  "+host.displayName())
            .setMessage(currentChoice+"ChatGPT sends audio through your computer to OpenAI for transcription. Local keeps audio on your computer.")
            .setPositiveButton("ChatGPT",(dialog,which)->select.accept(true))
            .setNeutralButton("Local",(dialog,which)->select.accept(false))
            .setNegativeButton("Cancel",null).show();
    }
    private String dictationLabel(Pc host) {
        Boolean choice=vault.chatGPTDictation(host);
        return "Dictation  ·  "+(choice==null?"Choose":choice?"ChatGPT":"Local");
    }

    String alertLabel(){return Alerts.enabled(this)?"Disable chat notifications":"Enable chat notifications";}
    @Override public void onRequestPermissionsResult(int code,String[] permissions,int[] results) {
        super.onRequestPermissionsResult(code,permissions,results);
        if(code==43) {
            Chat chat=microphoneRequest;
            microphoneRequest=null;
            if(chat==null || current!=chat) return;
            if(results.length>0 && results[0]==0) chat.dictate();
            else toast("Microphone access is off. You can still type.");
            return;
        }
        if(code==42) {
            if(results.length>0 && results[0]==0) alerts(true);
            else {alerts(false); toast("Notifications are off. Chat still works.");}
        }
    }

    private void home() { threads = new Threads(); show(pc.tavern?new Tavern():threads); }

    private final class Tavern extends Screen {
        final Pc host=pc;
        final LinearLayout top=box(true), heading=box(false), bar=box(true);
        final TextView title=single("SillyTavern",18,TEXT,true), state=single(host.displayName(),13,MUTED,false);
        final EditText text=field("Message character",true);
        final TextView send=button("Send",GREEN,WHITE,()->request("send"));
        final ListView list=new ListView(MainActivity.this);
        final List<JSONObject> rows=new ArrayList<>();
        String mode="cards",card="",chat="",session="",pending="",warning="";
        boolean writing;
        long revision=-1;
        int offset;
        final BaseAdapter adapter=new BaseAdapter(){
            public int getCount(){return rows.size();}
            public JSONObject getItem(int i){return rows.get(i);}
            public long getItemId(int i){return i+offset;}
            public int getViewTypeCount(){return 2;}
            public int getItemViewType(int i){return mode.equals("chat")?1:0;}
            public View getView(int i,View old,ViewGroup parent){
                JSONObject item=getItem(i);
                boolean message=mode.equals("chat"),user=item.optBoolean("user");
                TextView v=old==null?label("",16,TEXT,false):(TextView)old;
                String value=item.optString("label");
                v.setText(message&&value.trim().isEmpty()?(i==rows.size()-1&&!send.isEnabled()?"Thinking…":"(No visible text)"):value);
                v.setGravity(message&&user?Gravity.END:Gravity.START);
                padding(v,16,message?13:18);
                v.setBackgroundColor(message&&user?FAINT:Color.TRANSPARENT);
                return v;
            }
        };
        Tavern(){
            text.addTextChangedListener(new TextWatcher() {
                public void beforeTextChanged(CharSequence s,int start,int count,int after) {}
                public void onTextChanged(CharSequence s,int start,int before,int count) {}
                public void afterTextChanged(Editable s) {
                    if (current==Tavern.this) saveDraft();
                }
            });
            padding(top,8,10);
            top.setGravity(Gravity.CENTER_VERTICAL);
            top.addView(icon("back","Back",TEXT,this::up));
            gap(top,6);flex(top,heading);heading.addView(title);heading.addView(state);
            top.addView(icon("settings","Settings",TEXT,()->{if(!writing){saveDraft();show(new Connect());}}));
            body.addView(top);line(body);body.addView(note);notice("");
            flex(body,list);
            list.setAdapter(adapter);
            list.setOnItemClickListener((parent,v,i,id)->{
                if(loading||mode.equals("chat"))return;
                JSONObject r=rows.get(i);
                if(mode.equals("cards")){card=r.optString("id");request("history");}
                else{chat=r.optString("id");request(i==0?"new":"open");}
            });
            list.setOnScrollListener(new AbsListView.OnScrollListener(){
                public void onScrollStateChanged(AbsListView view,int n){}
                public void onScroll(AbsListView view,int first,int n,int total){
                    if(first==0&&n>0&&offset>0&&!loading)list.post(()->{
                        if(current==Tavern.this&&foreground&&mode.equals("chat")&&offset>0&&!loading&&list.getFirstVisiblePosition()==0)request("older");
                    });
                }
            });
            line(body);bar.setGravity(Gravity.CENTER_VERTICAL);padding(bar,10,8);
            flex(bar,text);bar.addView(send);body.addView(bar);bar.setVisibility(View.GONE);
        }
        String key(){return "tavern/"+card+"/"+chat;}
        void saveDraft(){
            if (!mode.equals("chat")) return;
            if (text.length()==0) drafts.remove(key());
            else drafts.put(key(),text.getText().toString());
        }
        void up(){
            if(writing)return;
            if(mode.equals("cards")){show(new Connect());return;}
            saveDraft();hideKeyboard();fetchVersion++;loading=false;pending="";warning="";
            request(mode.equals("chat")?"history":"cards");
        }
        void refresh(){request(mode.equals("chat")?"tail":mode);}
        void request(String action){
            boolean sending=action.equals("send");
            String draft=text.getText().toString();
            if(sending&&draft.trim().isEmpty())return;
            if(loading){if(sending&&!writing)pending=text.getText().toString();return;}
            main.removeCallbacks(tick);
            writing=sending||action.equals("new");
            if(writing){send.setEnabled(false);state.setText(sending?"Sending…":"Creating…");}
            String id=UUID.randomUUID().toString(),c=card,h=chat,s=session;
            long rev=revision;
            int start=offset;
            fetch(()->host.post("/tavern",new JSONObject().put("action",action).put("card",c).put("chat",h)
                .put("text",sending?draft:"").put("id",id).put("revision",rev).put("session",s).put("before",start)),r->{
                writing=false;
                if(sending){
                    warning=r.optBoolean("rejected")?"Send blocked. Draft kept.":"";
                    if(warning.isEmpty()&&draft.equals(text.getText().toString())){text.setText("");saveDraft();}
                }
                send.setEnabled(!r.optBoolean("busy"));
                if(!r.optBoolean("unchanged"))render(action,r);
                state.setText(r.optString("state"));notice(warning);
                send.setAlpha(send.isEnabled()?1f:.45f);
                if(!pending.isEmpty()){
                    String queued=pending;pending="";
                    if(rev==revision&&send.isEnabled()&&queued.equals(text.getText().toString())){request("send");return;}
                    notice("Chat changed. Check your draft before sending.");
                }
                if(mode.equals("chat"))later(r.optBoolean("busy")?240:1200);
            },e->{
                if(writing)warning="Check the latest chat before retrying.";
                pending="";writing=false;send.setEnabled(false);
                state.setText("Check connection");notice(e+" "+warning);
                if(mode.equals("chat"))later(2400);
                else if(action.equals("cards")||action.equals("history"))later(3000);
            });
        }
        void render(String action,JSONObject r){
            String next=r.optString("mode");
            boolean chatting=next.equals("chat"),opening=action.equals("open")||action.equals("new");
            if(opening){
                chat=r.optString("chat");text.setText(drafts.getOrDefault(key(),""));warning="";
            }
            title.setText(r.optString("title"));
            bar.setVisibility(chatting?View.VISIBLE:View.GONE);
            JSONArray items=r.optJSONArray("items");
            int first=list.getFirstVisiblePosition(),y=list.getChildCount()==0?0:list.getChildAt(0).getTop();
            boolean bottom=list.getLastVisiblePosition()>=rows.size()-1;
            boolean older=action.equals("older")&&revision==r.optLong("revision")&&r.optInt("offset")+items.length()==offset;
            int index=0,oldOffset=offset;
            if(!older){
                int tail=r.optInt("offset");
                if(chatting&&!opening&&oldOffset<=tail&&tail-oldOffset<rows.size()&&session.equals(r.optString("session"))){
                    index=tail-oldOffset;
                    rows.subList(index,rows.size()).clear();
                }else rows.clear();
            }
            mode=next;
            if(mode.equals("history")){JSONObject item=new JSONObject();try{item.put("label","+  New chat");}catch(JSONException ignored){}rows.add(item);index++;}
            for(int i=0;i<items.length();i++)rows.add(index+i,items.optJSONObject(i));
            revision=r.optLong("revision",-1);session=r.optString("session");
            offset=chatting&&!older&&index>0?oldOffset:r.optInt("offset");
            list.setStackFromBottom(chatting);adapter.notifyDataSetChanged();
            if(!chatting)list.setSelection(0);
            else if(older)list.setSelectionFromTop(first+items.length(),y);
            else if(opening||bottom||action.equals("send"))list.setSelection(rows.size()-1);
        }
    }


    private void show(Screen next) {
        cancelDictation();
        releaseMessage();
        hideKeyboard();
        main.removeCallbacks(tick);
        if (current instanceof Threads recent) recent.stopExpiry();
        if (current instanceof PagedScreen page) page.unsubscribe();
        if (current instanceof Chat chat) { chat.access.close(); chat.questions.close(); }
        if (current instanceof Usage usage) usage.panel.close();
        current = next;
        root.removeAllViews();
        flex(root,current.body);
        // ListView detaches its adapter observer while the chat covers the list.
        if (next instanceof Threads recent) recent.list.invalidateViews();
        if (foreground) current.refresh();
    }

    private void back() {
        if(current instanceof Tavern t){if(t.mode.equals("cards"))finish();else t.up();return;}
        if(current instanceof Connect setup&&pc!=null&&pc.tavern&&setup.expanded==null&&!setup.editing&&setup.pairing==null){home();return;}
        if (current instanceof Connect setup && setup.expanded!=null) {setup.collapseActions();return;}
        if (current instanceof Connect setup && (setup.editing || setup.pairing!=null) && pc!=null) {
            if (setup.pairing!=null) network.execute(setup.pairing::cancelPairing);
            show(new Connect());
            return;
        }
        if (dictation!=null && dictation.active()) {cancelDictation();return;}
        if (current instanceof Chat c && c.editor!=null) { c.closeEditor(); return; }
        if (current instanceof Chat c && c.sending) { toast("Waiting for the computer…"); return; }
        if (current instanceof Chat || current instanceof Usage || (current instanceof Connect && pc != null)) show(threads);
        else finish();
    }
    @Override public void onBackPressed() { back(); }
    private RouteWatch routes;
    private boolean firstStart=true;
    @Override public void onStart() {
        super.onStart();
        boolean created=firstStart;
        firstStart=false;
        ExportCache.worker.execute(()->ExportCache.foreground(getCacheDir(),created));
        foreground=true;
        Alerts.visibleActivities++;
        routes=new RouteWatch(this,main,()->{
            if (foreground && current instanceof PagedScreen page) page.reconnect(false);
            if (foreground && current instanceof Usage usage) usage.refresh();
        });
        current.refresh();
        restoreNotifications();
    }
    private void restoreNotifications() {
        if (pc!=null && !pc.tavern && Alerts.enabled(this) && getSystemService(android.app.NotificationManager.class).areNotificationsEnabled()
            && (Build.VERSION.SDK_INT<33 || checkSelfPermission(android.Manifest.permission.POST_NOTIFICATIONS)==0))
            Alerts.configure(this,true);
    }
    private final android.content.SharedPreferences.OnSharedPreferenceChangeListener completionChanges=(store,key)->{
        if (current instanceof Threads recent && key!=null && key.startsWith(recent.hostKey+"/")) {
            recent.list.removeCallbacks(recent.redrawDots);
            recent.list.postOnAnimation(recent.redrawDots);
        }
    };
    @Override protected void onResume() {
        Alerts.latest(this).registerOnSharedPreferenceChangeListener(completionChanges);
        super.onResume();
        resumed=true;
        if (current instanceof Connect setup) setup.refreshAlerts();
        if (current instanceof Threads recent) recent.list.invalidateViews();
        if (current instanceof Chat chat) chat.list.invalidate();
    }
    @Override protected void onPause() {
        Alerts.latest(this).unregisterOnSharedPreferenceChangeListener(completionChanges);
        resumed=false;
        super.onPause();
    }
    @Override public void onWindowFocusChanged(boolean focused) {
        super.onWindowFocusChanged(focused);
        if (focused && current instanceof Chat chat) chat.list.invalidate();
    }
    @Override public void onStop() {
        cancelDictation();
        releaseMessage();
        routes.close();
        if (current instanceof Usage usage) usage.panel.close();
        foreground=false;
        Alerts.visibleActivities--;
        if (current instanceof Chat chat) { chat.access.close(); chat.questions.connected(false); }
        if (current instanceof Threads recent) recent.stopExpiry();
        if (current instanceof PagedScreen page) page.unsubscribe();
        main.removeCallbacks(tick);
        super.onStop();
    }
    @Override public void onDestroy() { if (current instanceof Chat chat) { chat.access.close(); chat.questions.close(); } documents.clear(); vault.observe(pairingChanges,false); current=null; thumbnails.close(); network.shutdownNow(); super.onDestroy(); }

    private final Runnable tick = () -> { if (foreground && current != null) current.refresh(); };

    private String error(Exception ex) {
        if (ex instanceof Pc.Failure) return ex.getMessage();
        if (ex instanceof SSLException) return "Couldn’t verify this computer. Check its address and certificate.";
        return getString(ex instanceof JSONException ? R.string.unexpected_response : R.string.connection_error,
            getString(R.string.app_name));
    }

    private abstract class Screen {
        final LinearLayout body = box(false);
        final TextView note = label("",14,RED,false);
        boolean loading;
        int fetchVersion;
        abstract void refresh();

        void notice(String message) {
            padding(note,20,10);
            note.setText(message);
            note.setVisibility(message.isEmpty()?View.GONE:View.VISIBLE);
        }
        void later(int delay) {
            if (this != current || !foreground) return;
            main.removeCallbacks(tick);
            main.postDelayed(tick, delay);
        }
        <T> void fetch(Callable<T> work, Consumer<T> success, Consumer<String> failure) {
            int version=++fetchVersion;
            loading=true;
            network.execute(() -> {
                try {
                    T result = work.call();
                    main.post(() -> {
                        if (version!=fetchVersion) return;
                        loading=false;
                        if (this == current) success.accept(result);
                    });
                } catch (Exception e) {
                    main.post(() -> {
                        if (version!=fetchVersion) return;
                        loading=false;
                        if (this == current) failure.accept(error(e));
                    });
                }
            });
        }
    }

    private final class Connect extends Screen {
        final EditText address = field("Enter computer IP",false);
        final EditText port = field(Pc.DEFAULT_PORT,false);
        final TextView code = label("",24,GREEN,true);
        final TextView help = label("",15,MUTED,false);
        final TextView start;
        final TextView alertButton=button(alertLabel(),FAINT,GREEN,()->alerts(!Alerts.enabled(MainActivity.this)));
        final LinearLayout computers=box(false);
        HorizontalScrollView expanded;
        View actionsRow;
        boolean listOpen;
        final TextView pauseButton=button("",FAINT,GREEN,()->{
            Alerts.pause(MainActivity.this,Alerts.pausedUntil(MainActivity.this)==0);
            refreshAlerts();
        });
        final LinearLayout cacheSection=box(false);
        final TextView cacheButton=button("Clear file cache",PALE,GREEN,()->cacheSize(true));
        private boolean clearing;
        Pc pairing;
        long deadline;

        final boolean editing;
        final Pc addressTarget;
        Connect() { this(null,false); }
        Connect(Pc target,boolean rename) {
            addressTarget=target;
            editing=target!=null;
            ScrollView scroll = flex(body,new ScrollView(MainActivity.this));
            scroll.setFillViewport(true);
            LinearLayout content = box(false);
            scroll.addView(content);
            if (pc != null) {
                LinearLayout header=fill(content,box(true));
                header.setPadding(dp(6),dp(8),dp(6),0);
                header.addView(icon("back","Back",TEXT,MainActivity.this::back));
                flex(header,label(rename?"Rename computer":editing?"Edit IP":"Settings",22,TEXT,true));
            }
            LinearLayout page=fill(content,box(false));
            int inset=dp(pc==null?24:20);
            page.setPadding(inset,pc==null?dp(18):0,inset,dp(18));
            if (rename) {
                gap(page,24);
                fill(page,label(target.address,15,MUTED,true));
                gap(page,16);
                EditText name=field(target.address,false);
                name.setFilters(new android.text.InputFilter[]{new android.text.InputFilter.LengthFilter(64)});
                name.setText(target.nickname);
                name.selectAll();
                fill(page,entry("Computer name",name));
                gap(page,16);
                Runnable save=()->{
                    try {
                        vault.rename(target,name.getText().toString());
                        show(new Connect());
                    } catch(Exception ex) {name.setError("Could not save the name.");}
                };
                start=fill(page,button("Save",GREEN,WHITE,save));
                name.setImeOptions(EditorInfo.IME_ACTION_DONE);
                name.setOnEditorActionListener((v,id,event)->{
                    if(id!=EditorInfo.IME_ACTION_DONE)return false;
                    save.run();return true;
                });
                name.post(()->{
                    if(current==this && name.requestFocus()) getSystemService(android.view.inputmethod.InputMethodManager.class)
                        .showSoftInput(name,android.view.inputmethod.InputMethodManager.SHOW_IMPLICIT);
                });
                return;
            }
            if (editing) {
                String[] saved = target.address.split(":", 2);
                address.setText(saved[0]);
                address.setSelection(address.length());
                port.setText(saved[1]);
            } else {
                port.setText(Pc.DEFAULT_PORT);
            }
            if(pc==null) {
                gap(page,36);
                ImageView logo=add(page,new ImageView(MainActivity.this),dp(58),dp(58),0);
                logo.setImageResource(R.drawable.mark);
            }
            if(pc==null) {
                gap(page,16);
                fill(page,label("Connect a computer",28,TEXT,true));
            }
            if(editing) {
                gap(page,24);
                fill(page,single(target.displayName(),15,MUTED,true));
            }
            if (pc!=null && !editing) {
                fill(page,computers);
                renderComputers();

                section(page,"Add computer");
            }
            if(pc==null || editing)gap(page,8);
            fill(page,label(getString(editing?R.string.settings_help:R.string.connect_help,
                getString(R.string.app_name)),14,MUTED,false));
            gap(page,16);
            // Request a numeric keyboard without a decimal filter that rejects the second dot.
            address.setRawInputType(InputType.TYPE_CLASS_NUMBER | InputType.TYPE_NUMBER_FLAG_DECIMAL);
            port.setInputType(InputType.TYPE_CLASS_NUMBER);
            port.setSelectAllOnFocus(true);
            boolean inline = getResources().getConfiguration().screenWidthDp >= 350
                && getResources().getConfiguration().fontScale <= 1.15f;
            LinearLayout fields = fill(page,box(inline));
            add(fields,entry("IP address",address),inline?0:FULL,WRAP,inline?1:0);
            gap(fields,12);
            add(fields,entry("Port",port),inline?dp(94):FULL,WRAP,0);
            gap(page,16);
            start = fill(page,button(editing?"Save address":"Connect",GREEN,WHITE,this::connect));
            address.setImeOptions(EditorInfo.IME_ACTION_NEXT);
            address.setNextFocusForwardId(port.getId());
            port.setImeOptions(EditorInfo.IME_ACTION_DONE);
            port.setOnEditorActionListener((v,id,event) -> { if (id != EditorInfo.IME_ACTION_DONE) return false; connect(); return true; });
            fill(page,note); notice("");
            ((LinearLayout.LayoutParams)fill(page,code).getLayoutParams()).topMargin=dp(12);
            code.setTypeface(Typeface.MONOSPACE,Typeface.BOLD);
            code.setGravity(Gravity.CENTER);
            code.setAutoSizeTextTypeUniformWithConfiguration(10,24,1,TypedValue.COMPLEX_UNIT_SP);
            code.setMaxLines(1);
            code.setHeight(dp(60));
            code.setBackground(shape(PALE,16,0));
            code.setVisibility(View.GONE);
            fill(page,help);
            help.setPadding(0,dp(10),0,0);
            help.setVisibility(pc==null?View.VISIBLE:View.GONE);
            if(editing)return;
            if(pc==null) {
                gap(page,18);
                help.setText("Use the same Wi-Fi or a private network that connects both devices.");
            } else section(page,"Notifications");
            fill(page,alertButton);
            if (pc!=null) {
                gap(page,8);
                fill(page,pauseButton);
                refreshAlerts();
            }
            gap(page,8);
            fill(page,button("Completed chats settings  ›",FAINT,GREEN,()->notificationChannel(true)));
            if (pc!=null) {
                gap(page,8);
                fill(page,button("PC connection settings  ›",FAINT,GREEN,()->notificationChannel(false)));
            }
            gap(page,8);
            boolean xiaomi=xiaomiBatterySettings();
            fill(page,button("Battery settings  ›",FAINT,GREEN,()->batterySettings(xiaomi)));
            boolean autostart=autostartPage().resolveActivity(getPackageManager())!=null;
            if (autostart) {
                gap(page,8);
                fill(page,button("Autostart settings  ›",FAINT,GREEN,MainActivity.this::autostartSettings));
            }
            gap(page,12);
            if (pc!=null) {
                fill(page,label("Completed chats also covers questions and approvals while CoDirex is in the background.",14,MUTED,false));
                gap(page,6);
                fill(page,label("To hide the ongoing notification, turn off PC connection.",14,MUTED,false));
                gap(page,6);
            }
            String batteryHint=xiaomi
                ?"For background notifications, choose No restrictions under Battery saver."
                :"Allow background usage for notifications. Choose Unrestricted if available.";
            if (autostart) batteryHint+=" Enable background autostart for CoDirex to keep notifications when you swipe the app away.";
            fill(page,label(batteryHint,14,MUTED,false));
            fill(page,cacheSection);
            cacheSection.setVisibility(View.GONE);
            if(pc!=null)section(cacheSection,"Cache");
            else gap(cacheSection,12);
            enabled(cacheButton,false);
            fill(cacheSection,cacheButton);
        }

        void refreshAlerts() {
            alertButton.setText(alertLabel());
            if(editing || pc==null)return;
            long until=Alerts.pausedUntil(MainActivity.this);
            enabled(pauseButton,Alerts.enabled(MainActivity.this));
            pauseButton.setText(until==0?"Pause notifications for 1 hour":
                "Resume notifications · Paused until "+android.text.format.DateFormat.getTimeFormat(MainActivity.this).format(new java.util.Date(until)));
            if(current==this && pairing==null && until!=0)
                later((int)Math.min(3600000,Math.max(1,until-System.currentTimeMillis())));
        }

        void section(LinearLayout parent,String title) {
            gap(parent,24);
            fill(parent,label(title,18,TEXT,true));
            gap(parent,12);
        }

        void renderComputers() {
            collapseActions();
            computers.removeAllViews();
            section(computers,"Active computer");
            try {
                List<Pc> savedHosts=vault.all();
                if(savedHosts.size()<2)listOpen=false;
                for(Pc saved:savedHosts) {
                    boolean active=Vault.same(saved,pc);
                    if(!active && !listOpen)continue;
                    Pc host=active?pc:saved;
                    if(!active)gap(computers,8);
                    LinearLayout row=fill(computers,box(true));
                    row.setPadding(dp(14),dp(4),dp(2),dp(4));
                    LinearLayout info=flex(row,box(false));
                    fill(info,single(host.displayName(),16,active?GREEN:TEXT,true));
                    if(!host.nickname.isEmpty())fill(info,single(host.address,13,MUTED,false));
                    row.setMinimumHeight(dp(56));
                    if(active && savedHosts.size()>1) {
                        View arrow=icon("expand",null,GREEN,null);
                        arrow.setRotation(listOpen?180:0);
                        row.addView(arrow);
                        clickable(row,PALE,16,()->{
                            listOpen=!listOpen;
                            renderComputers();
                        });
                    } else if(active)row.setBackground(shape(PALE,16,0));
                    else clickable(row,FAINT,16,()->switchComputer(host));
                    row.setOnLongClickListener(v->{toggleActions(host,row);return true;});
                }
            } catch(Exception ex) {notice("Could not load saved computers.");}
        }

        void collapseActions() {
            if(expanded==null)return;
            computers.removeView(expanded);
            expanded=null;
            actionsRow=null;
        }

        void toggleActions(Pc host,LinearLayout row) {
            if(pairing!=null || current!=this)return;
            boolean close=row==actionsRow;
            collapseActions();
            if(close)return;
            hideKeyboard();
            actionsRow=row;
            expanded=new HorizontalScrollView(MainActivity.this);
            expanded.setFillViewport(true);
            computers.addView(expanded,computers.indexOfChild(row)+1,new LinearLayout.LayoutParams(FULL,WRAP));
            LinearLayout actions=box(true);
            expanded.addView(actions,WRAP,WRAP);
            computerAction(actions,"Rename",GREEN,()->show(new Connect(host,true)));
            computerAction(actions,"Edit IP",GREEN,()->show(new Connect(host,false)));
            TextView engine=computerAction(actions,"Dictation",GREEN,null);
            engine.setContentDescription(dictationLabel(host));
            engine.setOnClickListener(v->chooseDictation(host,online->{
                if(current!=this || actionsRow!=row)return;
                try {
                    for(Pc saved:vault.all()) if(Vault.same(saved,host)) {
                        vault.setDictation(saved,online);
                        engine.setContentDescription(dictationLabel(saved));
                        return;
                    }
                    renderComputers();
                    notice("This computer is no longer paired.");
                } catch(Exception ex) {notice("Could not save dictation settings.");}
            }));
            computerAction(actions,"Forget",RED,()->forgetComputer(host));
        }

        TextView computerAction(LinearLayout actions,String title,int color,Runnable action) {
            TextView option=button(title,0,color,action);
            option.setTextSize(14);
            option.setMaxLines(1);
            padding(option,6,6);
            return add(actions,option,WRAP,WRAP,1);
        }

        void forgetComputer(Pc host) {
            String identity=host.nickname.isEmpty()?host.address:host.nickname+" ("+host.address+")";
            new AlertDialog.Builder(MainActivity.this).setTitle("Forget computer?")
                .setMessage("Remove "+identity+" and its drafts from this phone? Revoke access on your computer too.")
                .setNegativeButton("Cancel",null).setPositiveButton("Forget",(d,w)->{
                    if(current!=this || pairing!=null)return;
                    try {
                        vault.forget(host);
                        if(Vault.same(host,pc))activate(vault.load(),true);
                        else {
                            workspaces.remove(Alerts.key(host));
                            renderComputers();
                        }
                    } catch(Exception ex) {toast("Could not remove this computer.");}
                }).show();
        }

        void switchComputer(Pc selected) {
            if(current!=this || pairing!=null)return;
            try {
                for(Pc target:vault.all()) if(Vault.same(target,selected)) {
                    vault.save(target);activate(target,false,this);return;
                }
                notice("This computer is no longer paired.");
            } catch(Exception e) { notice("Could not switch computers."); }
        }

        LinearLayout entry(String title, EditText field) {
            LinearLayout column = box(false);
            field.setId(View.generateViewId());
            fill(column,label(title,14,TEXT,true)).setLabelFor(field.getId());
            gap(column,8);
            field.setBackground(shape(WHITE,15,LINE));
            padding(field,14,16);
            fill(column,field);
            return column;
        }

        void connect() {
            hideKeyboard();
            if (pairing != null) {
                network.execute(pairing::cancelPairing);
                show(new Connect());
                return;
            }
            try {
                String addr = Pc.endpoint(address.getText().toString(),port.getText().toString());
                if (editing) {
                    Pc updated=vault.updateAddress(addressTarget,addr);
                    if(Vault.same(pc,updated)) activate(updated,false);
                    else show(new Connect());
                } else {
                    for(Pc saved:vault.all()) if(saved.address.equals(addr)) {
                        notice("This address is already saved. Select it under Active computer.");
                        return;
                    }
                    collapseActions();
                    pairing=vault.fresh(addr);
                    computers.setVisibility(View.GONE);
                    deadline=SystemClock.elapsedRealtime()+120000;
                    address.setEnabled(false);
                    port.setEnabled(false);
                    start.setText("Cancel pairing");
                    notice("");
                    help.setVisibility(View.VISIBLE);
                    help.setText("Connecting…");
                    refresh();
                }
            } catch (Exception e) { notice(error(e)); }
        }

        void failed(String reason) {
            computers.setVisibility(View.VISIBLE);
            pairing=null; address.setEnabled(true); port.setEnabled(true); start.setText("Connect");
            code.setVisibility(View.GONE); notice(reason); help.setVisibility(View.GONE);
        }

        private void cacheSize(boolean clear) {
            if (clearing) return;
            if (clear) {
                clearing=true;
                enabled(cacheButton,false);
            }
            ExportCache.worker.execute(()->{
                long bytes=clear?ExportCache.trim(getCacheDir(),true):ExportCache.size(getCacheDir());
                main.post(()->{
                    if (clear) clearing=false;
                    if (current!=this || clearing) return;
                    cacheSection.setVisibility(pc!=null || bytes>0?View.VISIBLE:View.GONE);
                    cacheButton.setText("Clear file cache · "+android.text.format.Formatter.formatShortFileSize(MainActivity.this,bytes));
                    enabled(cacheButton,bytes>0);
                    if (clear) toast(bytes==0?"File cache cleared":"Some files are still in use or could not be removed.");
                });
            });
        }

        @Override void refresh() {
            if (editing)return;
            refreshAlerts();
            if (pairing==null) cacheSize(false);
            if (pairing==null || loading) return;
            if (SystemClock.elapsedRealtime() > deadline) { failed("Pairing expired. Try again."); return; }
            Pc candidate = pairing;
            fetch(() -> {
                try { return candidate.pair(vault::replacementKey); }
                catch (Pc.Failure | SSLException e) { throw e; }
                catch (java.io.IOException e) {
                    if (candidate.hasCertificate()) return null;
                    throw e;
                }
            }, ok -> {
                if (ok == null) {
                    notice("Connection lost. Retrying this pairing…");
                    later(2000);
                    return;
                }
                notice("");
                try {
                    if (ok) {
                        vault.save(candidate);
                        activate(candidate,false);
                    } else {
                        code.setText(candidate.code()); code.setVisibility(View.VISIBLE);
                        help.setText("Enter this PIN on your computer within 2 minutes. Never share it with anyone.");
                        later(2000);
                    }
                } catch (Exception e) { failed("Couldn’t save this connection securely. Pair again."); }
            },this::failed);
        }
    }

    private String age(long ageMs) {
        long minutes=ageMs/60000L;
        if (minutes < 1) return "Now";
        if (minutes < 60) return minutes+"m";
        if (minutes < 1440) return minutes/60+"h";
        return minutes/1440+"d";
    }
    private static String projectName(JSONObject item) {
        return item.isNull("projectName") ? "" : item.optString("projectName").trim();
    }
    private String cursor(JSONObject data) {
        return data.isNull("nextCursor") ? "" : data.optString("nextCursor");
    }
    private abstract class Rows extends BaseAdapter {
        final ArrayList<JSONObject> data = new ArrayList<>();
        public int getCount() { return data.size(); }
        public JSONObject getItem(int i) { return data.get(i); }
        public long getItemId(int i) { return i; }
    }

    private abstract class PagedScreen extends Screen {
        final TextView more;
        boolean pendingPage;
        PullIndicator pull;

        FrameLayout pullArea(ListView list, TextView label, java.util.function.BooleanSupplier allowed, Runnable load) {
            PullIndicator.Area viewport=flex(body,new PullIndicator.Area(MainActivity.this,list,label,allowed,load));
            pull=viewport.pull;
            return viewport;
        }

        PagedScreen(String label) {
            more = button(label,0,GREEN,() -> {
                // A tap during a load should use the returned cursor.
                if (loading && !independentHistory()) pendingPage=true;
                else load(true);
            });
        }

        boolean independentHistory() { return false; }
        abstract void load(boolean older);
        private LiveSocket stream;
        boolean subscribed() { return stream!=null; }
        private int generation;
        private Runnable deferred;
        private boolean initial;
        boolean legacy;

        void retryConnection() {
            reconnect(true);
            if (Alerts.enabled(MainActivity.this)) {
                try {
                    startForegroundService(new Intent(MainActivity.this,Alerts.class).putExtra("retry",true));
                } catch (IllegalStateException unavailable) { /* Background retry remains scheduled. */ }
            }
        }

        void reconnect(boolean manual) {
            main.removeCallbacks(tick);
            unsubscribe();
            // Retire outstanding page reads only. Writes own their completion and refresh.
            fetchVersion++;
            loading=false;
            pendingPage=false;
            more.setEnabled(true);
            if (!manual || this instanceof Chat) pull.finish();
            if (this instanceof Chat chat) {
                chat.historyGeneration++;
                chat.fetchingHistory=false;
                if (chat.sending) return;
                if (chat.sliced && chat.pager.remaining>0) chat.pager.failed=false;
            }
            refresh();
        }

        void unsubscribe() {
            generation++;
            deferred=null;
            if (stream!=null) stream.stop();
            stream=null;
            if (initial) loading=false;
            initial=false;
        }

        @Override void refresh() {
            if ((loading && !initial) || (this instanceof Chat && selectingMessage())) { later(300); return; }
            unsubscribe();
            load(false);
        }

        void subscribe(Consumer<JSONObject> success, Consumer<String> failure) {
            Chat chat=this instanceof Chat c?c:null;
            String search=this instanceof Threads t?t.query:"";
            int version=++generation;
            initial=loading=true;
            stream=new LiveSocket(pc,chat==null?"":chat.id,search,page->{
                if (chat!=null) chat.preparePage(page);
                main.post(()->{
                    if (version!=generation || current!=this || !foreground) return;
                    if(chat!=null && page.optBoolean("archived") && chat.id.equals(page.optString("id"))) {
                        threads.rows.data.removeIf(row->chat.id.equals(row.optString("id")));
                        threads.rows.notifyDataSetChanged();
                        show(threads);
                        toast("Chat archived.");
                        return;
                    }
                    if (initial) { initial=false; loading=false; }
                    // A manual older page owns list position until it finishes.
                    if (loading) deferred=()->success.accept(page);
                    else success.accept(page);
                });
            },(ex,unsupported)->main.post(()->{
                if (version!=generation || current!=this) return;
                unsubscribe();
                if (unsupported) { legacy=true; later(0); }
                else failure.accept(error(ex));
            }));
        }

        void drainPage() {
            Runnable pending=deferred;
            deferred=null;
            if (pending!=null) pending.run();
        }

        void fetchPage(boolean older, Callable<JSONObject> work, Consumer<JSONObject> success,
                       Consumer<String> failure) {
            pendingPage=false;
            if (!older && !legacy) {
                subscribe(reply->{
                    success.accept(reply);
                    if (pendingPage && foreground) load(true);
                },failure);
                return;
            }
            if (!independentHistory()) more.setEnabled(!older);
            fetch(work, reply -> {
                if (!independentHistory()) more.setEnabled(true);
                success.accept(reply);
                drainPage();
                if (pendingPage && foreground) load(true);
            }, message -> {
                if (!independentHistory()) more.setEnabled(true);
                failure.accept(message);
                drainPage();
            });
        }
    }

    private void sessionMenu(String id,String title) {
        Pc host=pc;
        Screen owner=current;
        new AlertDialog.Builder(this).setTitle(title).setItems(new String[]{"Rename","Archive"},(dialog,index)->{
            if (pc!=host || current!=owner) return;
            if (index==0) {
                EditText name=field("Chat name",false);
                name.setText(title);
                name.selectAll();
                LinearLayout content=box(false);
                padding(content,16,6);
                fill(content,name);
                AlertDialog rename=new AlertDialog.Builder(this).setTitle("Rename chat").setView(content)
                    .setNegativeButton("Cancel",null).setPositiveButton("Rename",null).show();
                name.requestFocus();
                rename.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(v->{
                    String text=name.getText().toString().trim();
                    if (text.isEmpty()) { name.setError("Enter a name.");return; }
                    rename.dismiss();
                    if (pc==host && current==owner && !title.equals(text)) sessionAction("rename",id,"",text,"");
                });
            } else {
                new AlertDialog.Builder(this).setTitle("Archive chat?")
                    .setMessage("“"+title+"” will leave Recent chats. History is kept. Child chats may also be archived and their work stopped. Wait for active work to finish first.")
                    .setNegativeButton("Cancel",null).setPositiveButton("Archive",(d,w)->{
                        if (pc==host && current==owner) sessionAction("archive",id,"","","");
                    }).show();
            }
        }).show();
    }

    private void confirmUpload(List<Attachment> files,Runnable send) {
        long bytes=Attachment.total(files);
        if(bytes<=Attachment.LIMIT) {send.run();return;}
        if(bytes>Attachment.MAX) {toast("Choose files totaling at most 512 MiB.");return;}
        Screen owner=current;
        Pc host=pc;
        List<Attachment> selected=new ArrayList<>(files);
        String detail=String.format(Locale.US,"These files exceed the 32 MiB limit (%,d bytes selected). Upload in 4 MiB chunks?",bytes);
        for(Attachment f:files) if(f.image && f.size>Attachment.LIMIT) {
            detail+="\n\nImages over 32 MiB will be sent as original files. The model receives file references.";
            break;
        }
        new AlertDialog.Builder(this).setTitle("Large attachments").setMessage(detail)
            .setNegativeButton("Cancel",null).setPositiveButton("Upload in chunks",(d,w)->{
                if(owner==current && host==pc && selected.equals(files)) send.run();
                else toast("The draft changed. Check it before sending.");
            }).show();
    }

    private final Set<String> sessionRequests=new HashSet<>();
    private void sessionAction(String action,String id,String turn,String text,String project) {
        Pc host=pc;
        Screen owner=current;
        String key=Alerts.key(host)+"/"+id;
        if(!sessionRequests.add(key)) {toast("Waiting for the computer…");return;}
        NewChat compose=owner instanceof NewChat n?n:null;
        if(compose!=null) compose.submitting(true);
        List<Attachment> selected=compose==null?Collections.emptyList():new ArrayList<>(compose.files);
        ModelPicker.Choice settings=compose==null?null:turnSettings.get(compose.id);
        String provider=compose==null?"":compose.provider;
        String profile=compose==null?"":compose.access.selectedProfile();
        String requestId=UUID.randomUUID().toString();
        network.execute(()->{
            try {
                JSONObject payload=new JSONObject().put("action",action).put("id",id)
                    .put("requestId",requestId).put("turnId",turn).put("text",text).put("projectId",project);
                if(!profile.isEmpty()) payload.put("profile",profile);
                if(settings!=null) payload.put("settings",settings.payload()).put("settingsProvider",provider);
                if(!selected.isEmpty()) payload.put("files",Attachment.encode(getContentResolver(),selected,true,compose.photoPreviews,host,compose.documentPreviews));
                JSONObject result=host.post("/session",payload);
                if ((action.equals("create") || action.equals("branch")) && result.optString("id").isEmpty())
                    throw new JSONException("Missing chat ID");
                main.post(()->{
                    sessionRequests.remove(key);
                    if (pc!=host || isFinishing() || isDestroyed()) return;
                    if(compose!=null) {
                        compose.submitting(false);
                        selections.remove(compose.id);
                        turnSettings.remove(compose.id);
                        overrideProviders.remove(compose.id);
                        drafts.remove("newChat");
                        drafts.remove("newProject");
                        drafts.remove("newLabel");
                        if(result.has("warning")) {
                            String created=result.optString("id");
                            drafts.put(created,text);
                            if(!selected.isEmpty()) selections.put(created,new ArrayList<>(selected));
                            if(settings!=null) {turnSettings.put(created,settings);overrideProviders.put(created,provider);}
                            toast(result.optString("warning"));
                        }
                    }
                    if (action.equals("branch") && result.has("warning")) toast(result.optString("warning"));
                    if (action.equals("archive")) {
                        threads.rows.data.removeIf(row->id.equals(row.optString("id")));
                        threads.rows.notifyDataSetChanged();
                        if (current instanceof Chat c && c.id.equals(id)) show(threads);
                    } else if(action.equals("rename")) {
                        for (JSONObject row:threads.rows.data) if(id.equals(row.optString("id"))) {
                            try {row.put("title",text);} catch(JSONException ignored) {}
                        }
                        threads.rows.notifyDataSetChanged();
                        if(current instanceof Chat c && c.id.equals(id)) c.heading.setText(text);
                    } else if(current==owner) {
                        Chat created=new Chat(result);
                        if (action.equals("create") && !result.has("warning"))
                            created.showPendingMessage(requestId,"",text,selected);
                        show(created);
                        return;
                    } else toast("Chat created. Check Recent chats.");
                    if(current==threads) threads.reconnect(false);
                });
            } catch(Exception ex) {
                main.post(()->{
                    sessionRequests.remove(key);
                    if (pc!=host || isFinishing() || isDestroyed()) return;
                    if(compose!=null) compose.submitting(false);
                    String message=error(ex);
                    if(action.equals("create") || action.equals("branch"))
                        message+=" Check Recent chats before trying again.";
                    if(current==compose) compose.notice(message); else toast(message);
                });
            }
        });
    }

    private TextView compactButton(LinearLayout row,String text,int background,int color,Runnable action) {
        if(row.getChildCount()>0) gap(row,2);
        TextView button=add(row,button(text,background,color,action),WRAP,WRAP,0);
        compactAction(button);
        return button;
    }

    private void compactAction(View v) {
        LinearLayout.LayoutParams layout=(LinearLayout.LayoutParams)v.getLayoutParams();
        if (v instanceof TextView label) {
            label.setMinHeight(dp(40));
            padding(label,10,5);
        } else {
            layout.width=layout.height=dp(40);
        }
        layout.setMargins(dp(4),dp(4),dp(4),dp(4));
        v.setLayoutParams(layout);
    }

    private final class NewChat extends Chat {
        final TextView project=subtitle;
        NewChat() {
            super(new JSONObject(),true);
            project.setTextColor(GREEN);
            project.setMinHeight(dp(40));
            clickable(project,0,8,this::chooseProject);
            projectLabel();
            draft.post(()->{
                if(current==this && draft.requestFocus()) getSystemService(android.view.inputmethod.InputMethodManager.class)
                    .showSoftInput(draft,android.view.inputmethod.InputMethodManager.SHOW_IMPLICIT);
            });
        }
        void projectLabel() {project.setText(drafts.getOrDefault("newLabel","No project")+"  ▾");}
        void projectChanged() {
            supportsFiles=false;
            desktopChoice=null;
            modelOptions=null;
            access.newProject(drafts.getOrDefault("newProject",""));
            updateModelButton();
            loadModelLabel();
        }
        @Override void refresh() {
            if(!sending && !supportsFiles) projectChanged();
            else if(!sending) access.newProject(drafts.getOrDefault("newProject",""));
            buttons();
        }
        @Override void reconnect(boolean manual) { refresh(); }
        @Override void submit(String action,String expected) {
            if(applyingModel) {toast("Saving model settings…");return;}
            if(current!=this || sending || reading || !send.isEnabled() || !action.equals("send")) return;
            if(!supportsFiles && (!files.isEmpty() || turnSettings.containsKey(id) || !access.selectedProfile().isEmpty())) {
                toast("Load the model options before sending. Check the computer version.");
                loadModelLabel();
                return;
            }
            confirmUpload(files,()->sessionAction("create","","",draft.getText().toString(),drafts.getOrDefault("newProject","")));
        }
        void submitting(boolean busy) {
            sending=busy;
            if(busy)access.close();
            buttons();
            project.setEnabled(!busy && !loading);
            modelButton.setEnabled(!busy);
            notice(busy?"Sending…":"");
        }
        void chooseProject() {
            if (applyingModel || sending || loading || (dictation!=null && dictation.active())) return;
            Pc host=pc;
            project.setEnabled(false);
            project.setText("Loading projects…");
            fetch(()->host.post("/session",new JSONObject().put("action","projects")).getJSONArray("projects"),items->{
                projectLabel();project.setEnabled(!sending);
                if (sending || pc!=host || !foreground) return;
                String[] labels=new String[items.length()+1],ids=new String[labels.length];
                labels[0]="No project"; ids[0]="";
                HashMap<String,Integer> counts=new HashMap<>();
                for(int i=1;i<labels.length;i++) {
                    JSONObject row=items.optJSONObject(i-1);
                    ids[i]=row.optString("id");
                    labels[i]=row.optString("name");
                    if(labels[i].isEmpty()) labels[i]=ids[i];
                    counts.merge(labels[i],1,Integer::sum);
                }
                for(int i=1;i<labels.length;i++) if(counts.get(labels[i])>1) labels[i]+=" · "+ids[i];
                new AlertDialog.Builder(MainActivity.this).setTitle("Project")
                    .setSingleChoiceItems(labels,Arrays.asList(ids).indexOf(drafts.getOrDefault("newProject","")),(d,i)->{
                        d.dismiss();
                        if(pc!=host || current!=this || sending) return;
                        drafts.put("newProject",ids[i]);
                        drafts.put("newLabel",labels[i]);
                        notice("");projectLabel();projectChanged();
                    }).setNegativeButton("Cancel",null).show();
            },message->{
                projectLabel();project.setEnabled(!sending);
                if(!sending && pc==host) notice(message);
            });
        }
    }

    private final class Usage extends Screen {
        final UsagePanel panel=new UsagePanel(MainActivity.this,pc,body,MainActivity.this::back);
        @Override void refresh() { panel.connect(); }
    }

    private final class Threads extends PagedScreen {
        final ListView list = list();
        final EditText search = field("Search conversations",false);
        final TextView state;
        String query="", next="";
        boolean resetPosition;
        boolean reset=true, paged;
        long clockOffset=System.currentTimeMillis()-SystemClock.elapsedRealtime();
        long nextExpiry=Long.MAX_VALUE;
        final Runnable expire=()->{
            nextExpiry=Long.MAX_VALUE;
            if (current==this && foreground) list.invalidateViews();
        };
        void scheduleExpiry(long elapsed,long remaining) {
            if (current==this && foreground && elapsed+remaining<nextExpiry) {
                main.removeCallbacks(expire);
                nextExpiry=elapsed+remaining;
                main.postDelayed(expire,remaining);
            }
        }
        void stopExpiry() {
            main.removeCallbacks(expire);
            nextExpiry=Long.MAX_VALUE;
        }
        long sessionRevision;
        final String hostKey=Alerts.key(pc);
        final Runnable redrawDots=()->{ if (current==this && foreground) list.invalidateViews(); };
        final Rows rows = new Rows() {
            public View getView(int i, View old, ViewGroup parent) {
                JSONObject item = getItem(i);
                String s = ChatState.mode(item);
                LinearLayout card = box(false);
                clickable(card,0,14,() -> show(new Chat(item)));
                card.setOnLongClickListener(v->{
                    sessionMenu(item.optString("id"),item.optString("title"));
                    return true;
                });
                padding(card,9,14);
                LinearLayout row=fill(card,box(true));
                TextView name=flex(row,label(item.optString("title"),16,TEXT,true));
                name.setMaxLines(2); name.setEllipsize(TextUtils.TruncateAt.END);
                gap(row,8);
                long elapsed=SystemClock.elapsedRealtime();
                long time=item.optLong("activityAtMs",item.optLong("updatedAt")*1000L);
                if (time>0) {
                    long ageMs=Math.max(0,clockOffset+elapsed-time);
                    row.addView(single(age(ageMs),12,MUTED,false));
                    long unit=ageMs<3600000L?60000L:ageMs<86400000L?3600000L:86400000L;
                    scheduleExpiry(elapsed,unit-ageMs%unit);
                }
                long remaining=Alerts.unreadMillis(MainActivity.this,hostKey,item,clockOffset+elapsed);
                if (remaining>0) {
                    scheduleExpiry(elapsed,remaining);
                    gap(row,8);
                    View dot=add(row,new View(MainActivity.this),dp(9),dp(9),0);
                    dot.setBackground(shape(0xff2382fa,5,0));
                    dot.setContentDescription("Unread reply");
                }
                String project=projectName(item);
                boolean busy=ChatState.pending(s) || s.equals("active");
                boolean showStatus=busy || s.equals("systemError");
                if (showStatus || !project.isEmpty()) {
                    gap(card,7);
                    LinearLayout details=fill(card,box(true));
                    if (showStatus)
                        details.addView(single("●  "+ChatState.status(s),12,ChatState.pending(s)?0xff946100:s.equals("active")?GREEN:RED,true));
                    if (!project.isEmpty()) {
                        if (showStatus) gap(details,12);
                        flex(details,single(project,13,MUTED,false));
                    }
                }
                return card;
            }
        };
        Threads() {
            super("Show more");
            LinearLayout top=fill(body,box(true));
            padding(top,12,8);
            ImageView logo=add(top,new ImageView(MainActivity.this),dp(34),dp(34),0);
            logo.setImageResource(R.drawable.mark);
            gap(top,10);
            LinearLayout titles=flex(top,box(false));
            fill(titles,single(getString(R.string.app_name),19,TEXT,true));
            state=fill(titles,single(pc.displayName(),12,MUTED,false));
            top.addView(icon("usage","Usage",TEXT,()->show(new Usage())));
            top.addView(icon("settings","Settings",TEXT,() -> show(new Connect())));
            LinearLayout area=fill(body,box(false));
            padding(area,20,8);
            fill(area,label("Recent chats",27,TEXT,true));
            gap(area,14);
            LinearLayout bar=fill(area,box(true));
            bar.setBackground(shape(FAINT,18,0));
            bar.addView(icon("search","Search",MUTED,this::restart));
            flex(bar,search); search.setPadding(0,0,dp(12),0);
            View clearSearch=icon("clear","Clear search",MUTED,()->search.getText().clear());
            clearSearch.setVisibility(View.GONE);
            bar.addView(clearSearch);
            search.setImeOptions(EditorInfo.IME_ACTION_SEARCH);
            search.setOnEditorActionListener((v,action,event) -> { restart(); return true; });
            search.addTextChangedListener(new TextWatcher() {
                public void beforeTextChanged(CharSequence s,int start,int count,int after){}
                public void onTextChanged(CharSequence s,int start,int before,int count){}
                public void afterTextChanged(Editable s){
                    boolean empty=s.length()==0;
                    clearSearch.setVisibility(empty?View.GONE:View.VISIBLE);
                    reset=true;
                    later(empty?0:450);
                }
            });
            fill(body,note); notice("");
            // Renew the subscription while preserving search and older pages.
            FrameLayout recent=pullArea(list,null,()->true,()->{
                hideKeyboard();
                state.setText("Connecting…");
                notice("");
                retryConnection();
            });
            View compose=icon("edit","New chat",WHITE,null);
            clickable(compose,GREEN,28,()->show(new NewChat()));
            compose.setElevation(dp(4));
            FrameLayout.LayoutParams floating=new FrameLayout.LayoutParams(dp(56),dp(56),Gravity.BOTTOM|Gravity.END);
            floating.setMarginEnd(dp(18));
            floating.bottomMargin=dp(16);
            recent.addView(compose,floating);
            LinearLayout footer=box(false);
            gap(footer,4);
            fill(footer,more); more.setVisibility(View.GONE); gap(footer,76);
            list.addFooterView(footer,null,false);
            list.setAdapter(rows);
        }
        void restart() { reset=true; hideKeyboard(); refresh(); }
        @Override void load(boolean older) {
            if (loading) { if (reset) later(400); return; }
            if (older && (next.isEmpty() || reset)) return;
            String term=search.getText().toString().trim();
            boolean clear = reset || !term.equals(query);
            if (clear) { paged=false; resetPosition=true; }
            reset=false;
            String anchor=older?next:"";
            if (clear && !term.equals(query)) {
                rows.data.clear();rows.notifyDataSetChanged();more.setVisibility(View.GONE);
            }
            query=term;
            if (clear || rows.data.isEmpty()) state.setText("Connecting…");
            Pc host=pc;
            fetchPage(older,() -> {
                JSONObject args=new JSONObject();
                if (!term.isEmpty()) args.put("search",term);
                if (!anchor.isEmpty()) args.put("cursor",anchor);
                return host.post("/threads",args);
            },reply -> {
                pull.finish();
                if (reset) { later(100); return; }
                state.setText("Connected  ·  "+host.displayName());
                long serverTime=reply.optLong("serverTime");
                if (serverTime>0) clockOffset=serverTime*1000L-SystemClock.elapsedRealtime();
                long revision=reply.optLong("sessionRevision");
                if(!older && sessionRevision!=revision) paged=false;
                if(!older) sessionRevision=revision;
                JSONArray data=reply.optJSONArray("data");
                LinkedHashMap<String,JSONObject> merged=new LinkedHashMap<>();
                if (older) for (JSONObject o:rows.data) merged.put(o.optString("id"),o);
                if (data!=null) for (int i=0;i<data.length();i++) {
                    JSONObject o=data.optJSONObject(i);
                    if (o!=null) {
                        Alerts.observe(MainActivity.this,hostKey,o);
                        merged.put(o.optString("id"),o);
                    }
                }
                boolean toTop=resetPosition;
                resetPosition=false;
                if (older) paged=true;
                if (!older && paged) {
                    for (JSONObject o:rows.data) merged.putIfAbsent(o.optString("id"),o);
                } else next=cursor(reply);
                int index = list.getFirstVisiblePosition();
                int offset = list.getChildCount()==0 ? 0 : list.getChildAt(0).getTop()-list.getPaddingTop();
                boolean changed=rows.getCount()!=merged.size();
                String visible=index<rows.getCount()?rows.getItem(index).optString("id"):"";
                int pos=0, restore=-1;
                for (Map.Entry<String,JSONObject> entry:merged.entrySet()) {
                    if (entry.getKey().equals(visible)) restore=pos;
                    if (!changed && !entry.getValue().toString().equals(rows.getItem(pos).toString())) changed=true;
                    pos++;
                }
                if (changed) {
                    rows.data.clear(); rows.data.addAll(merged.values()); rows.notifyDataSetChanged();
                    if (!toTop && index>0 && restore>=0) list.setSelectionFromTop(restore,offset);
                }
                more.setVisibility(next.isEmpty()?View.GONE:View.VISIBLE);
                notice(rows.data.isEmpty()?"No conversations found.":"");
                if (toTop && changed) list.setSelection(0);
                if (legacy) later(6500);
            },message -> {
                pull.finish();
                state.setText("Disconnected  ·  "+host.displayName()); notice(message+" Retrying…");
                later(5000);
            });
        }
    }

    private static int mediaIndex(JSONObject item,String field,int file) {
        JSONArray indices=item.optJSONArray(field);
        for (int i=0;indices!=null && i<indices.length();i++) if (indices.optInt(i,-1)==file) return i;
        return -1;
    }

    private static final int ATTACHMENT_GAP_DP=8;
    private enum CardLayout { EDITOR, BUBBLE, MESSAGE, ACTIVITY }

    private class EditFiles {
        final Chat chat;
        final JSONArray original;
        final Set<Integer> removed=new LinkedHashSet<>();
        final List<Attachment> added=new ArrayList<>();
        final LinearLayout files=box(true);
        final View attach;
        final boolean supports;
        final String revision;
        boolean saving;

        final JSONObject item;
        final boolean queued;

        EditFiles(Chat chat,JSONObject full,LinearLayout pad,boolean supports,JSONObject queueItem) {
            queued=queueItem!=null;
            item=queued?queueItem:full;
            this.chat=chat;
            original=full.optJSONArray("attachments");
            revision=full.optString("fileRevision");
            this.supports=supports;
            LinearLayout strip=fill(pad,box(true));
            strip.setGravity(Gravity.CENTER_VERTICAL);
            attach=add(strip,icon("attach","Add files",GREEN,null),dp(40),dp(40),0);
            HorizontalScrollView tray=flex(strip,new HorizontalScrollView(MainActivity.this));
            tray.setHorizontalScrollBarEnabled(false);
            tray.addView(files,WRAP,WRAP);
            attach.setOnClickListener(v->chat.attachmentMenu(v,this));
        }

        boolean active() {return chat.editFiles==this;}
        boolean changed() {return !removed.isEmpty() || !added.isEmpty();}

        int count() {return (original==null?0:original.length())-removed.size()+added.size();}

        void render() {
            files.removeAllViews();
            if(original!=null) for(int i=0;i<original.length();i++) {
                int index=i;
                if(removed.contains(i)) continue;
                chat.storedCard(files,item,index,original.optString(i),queued,CardLayout.EDITOR,removal(()->removed.add(index)));
            }
            for(Attachment f:added) chat.fileCard(files,f,removal(()->added.remove(f)),CardLayout.EDITOR,null);
            ((View)files.getParent()).setVisibility(count()==0?View.GONE:View.VISIBLE);
            attach.setVisibility(supports && count()<4?View.VISIBLE:View.GONE);
            enabled(attach,!chat.reading && !saving);
        }

        Runnable removal(Runnable remove) {
            return !supports || saving?null:()->{
                remove.run();
                render();
            };
        }
    }

    private final class QueueDraft extends EditFiles {
        final AlertDialog dialog;
        final EditText field;

        @Override boolean active() {return dialog.isShowing();}
        @Override void render() {
            super.render();
            dialog.getButton(AlertDialog.BUTTON_POSITIVE).setEnabled(!chat.reading && !saving);
        }

        QueueDraft(Chat chat,JSONObject item,JSONObject full) {
            this(chat,item,full,MainActivity.this.box(false));
        }

        QueueDraft(Chat chat,JSONObject item,JSONObject full,LinearLayout pad) {
            super(chat,full,pad,full.optBoolean("editFiles"),item);
            padding(pad,16,8);
            field=fill(pad,field("Message",true));
            field.setMaxLines(6);
            field.setText(full.optString("draft"));
            field.setSelection(field.length());
            ScrollView scroll=new ScrollView(MainActivity.this);
            scroll.addView(pad);
            dialog=new AlertDialog.Builder(MainActivity.this).setTitle("Edit queued message")
                .setView(scroll).setNegativeButton("Cancel",null).setPositiveButton("Save",null).show();
            dialog.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(v->{
                String revised=field.getText().toString();
                if(chat.reading || chat.followUps.busy) return;
                if(revised.trim().isEmpty() && count()==0) {
                    field.setError("Enter a message or attach a file.");return;
                }
                if(revised.getBytes(java.nio.charset.StandardCharsets.UTF_8).length>65536) {
                    field.setError("Limit the message to 64 KB.");return;
                }
                if(revised.equals(full.optString("draft")) && removed.isEmpty() && added.isEmpty()) {
                    dialog.dismiss();
                    return;
                }
                confirmUpload(added,()->{
                    if(active()) chat.followUps.queueRequest(chat,item,"edit",revised,"",this);
                });
            });
            render();
            field.requestFocus();
            field.post(()->getSystemService(android.view.inputmethod.InputMethodManager.class)
                .showSoftInput(field,android.view.inputmethod.InputMethodManager.SHOW_IMPLICIT));
        }

        void saving(boolean value) {
            saving=value;
            dialog.setCancelable(!value);
            dialog.getButton(AlertDialog.BUTTON_NEGATIVE).setEnabled(!value);
            dialog.getButton(AlertDialog.BUTTON_POSITIVE).setText(value?"Saving…":"Save");
            field.setEnabled(!value);
            render();
        }

    }

    private final class FollowUps extends ListView {
        final Chat owner;
        final ArrayList<JSONObject> entries=new ArrayList<>();
        String thread="", signature="";
        final BaseAdapter bubbles = new BaseAdapter() {
            public int getCount() { return entries.size(); }
            public String getItem(int i) {
                JSONObject item=entries.get(i);
                if(item.has("caption")) return item.optString("caption");
                String text=item.optString("text");
                JSONArray names=item.optJSONArray("attachments");
                if(names==null || names.length()==0) return text;
                List<String> labels=new ArrayList<>();
                for(int n=0;n<names.length();n++) labels.add(names.optString(n));
                String prefix=String.join(" · ",labels);
                if(text.equals(prefix)) return "";
                return text.startsWith(prefix+"\n")?text.substring(prefix.length()+1):text;
            }
            public long getItemId(int i) { return i; }
            public View getView(int i, View old, ViewGroup parent) {
                LinearLayout row=box(true);
                row.setGravity(Gravity.END|Gravity.CENTER_VERTICAL);
                row.setPadding(dp(32),dp(2),0,dp(2));
                LinearLayout bubble=add(row,box(true),WRAP,WRAP,0);
                bubble.setBackground(shape(PALE,18,0));
                padding(bubble,12,9);
                add(bubble,icon("clock","Queued",GREEN,null),dp(17),dp(17),0);
                gap(bubble,7);
                JSONObject item=entries.get(i);
                row.setOnClickListener(v->{
                    if (!(current instanceof Chat chat) || chat.followUps!=FollowUps.this) return;
                    if (!item.has("revision")) {
                        LinearLayout body=box(false);
                        padding(body,20,12);
                        if(item.has("attachments")) new EditFiles(chat,item,body,false,item).render();
                        fill(body,label(getItem(i),16,TEXT,false));
                        ScrollView scroll=new ScrollView(MainActivity.this);
                        scroll.addView(body);
                        new AlertDialog.Builder(MainActivity.this).setTitle("Queued message")
                            .setView(scroll).setPositiveButton("Done",null).show();
                        return;
                    }
                    queueRequest(chat,item,item.optBoolean("recovery")?"recovery":"view","",chat.turn);
                });
                JSONArray names=item.optJSONArray("attachments");
                LinearLayout content=add(bubble,box(false),WRAP,WRAP,0);
                String caption=getItem(i);
                if (names!=null && names.length()>0) {
                    owner.attachmentStrip(content,item,names,CardLayout.BUBBLE);
                    if (!caption.isEmpty()) gap(content,4);
                }
                if (!caption.isEmpty()) {
                    TextView text=add(content,label(caption,14,TEXT,false),WRAP,WRAP,0);
                    text.setMaxLines(2);
                    text.setEllipsize(TextUtils.TruncateAt.END);
                }
                return row;
            }
        };

        boolean busy;
        void queueRequest(Chat chat, JSONObject item, String action, String text, String turn) {
            queueRequest(chat,item,action,text,turn,null);
        }

        void queueRequest(Chat chat, JSONObject item, String action, String text, String turn, QueueDraft edit) {
            if (busy || current!=chat || chat.followUps!=this) return;
            boolean read=action.equals("view") || action.equals("recovery");
            if(edit!=null) edit.saving(true);
            busy=true;
            Pc host=pc;
            network.execute(()->{
                try {
                    JSONObject payload=new JSONObject().put("id",chat.id)
                        .put("action",action).put("itemId",item.getString("id"))
                        .put("revision",item.getString("revision")).put("requestId",UUID.randomUUID().toString())
                        .put("turnId",turn).put("text",action.equals("steer")?"":text);
                    if(edit!=null) {
                        if(!edit.removed.isEmpty()) payload.put("removeAttachments",new JSONArray(edit.removed));
                        if(!edit.added.isEmpty()) payload.put("files",Attachment.encode(getContentResolver(),edit.added,chat.videoFrames,chat.photoPreviews,host,chat.documentPreviews));
                    }
                    JSONObject result=host.post("/queue",payload);
                    main.post(()->{
                        busy=false;
                        if (edit!=null) edit.dialog.dismiss();
                        if (current!=chat || pc!=host) return;
                        if (action.equals("steer")) {
                            chat.showPendingMessage(result.optString("steerId"),turn,text,Collections.emptyList());
                        }
                        if (read) queueDialog(chat,item,result,turn);
                        else if (!chat.sending && (!action.equals("steer") || !chat.subscribed())) chat.refresh();
                    });
                } catch(Exception e) {
                    main.post(()->{
                        busy=false;
                        if (current!=chat || pc!=host) {
                            if(edit!=null) edit.dialog.dismiss();
                            return;
                        }
                        if (edit!=null) edit.saving(false);
                        AlertDialog.Builder warning=new AlertDialog.Builder(MainActivity.this)
                            .setTitle("Check the queue").setMessage(error(e)).setPositiveButton("OK",null);
                        if (action.equals("edit")) warning.setNeutralButton("Copy edit",(d,w)->copyMessage(text));
                        warning.show();
                        if (!chat.sending) chat.refresh();
                    });
                }
            });
        }

        void queueDialog(Chat chat,JSONObject item,JSONObject full,String turn) {
            boolean recovery=item.optBoolean("recovery");
            LinearLayout body=box(false);
            padding(body,20,12);
            if (recovery) {
                fill(body,label("This copy will not run. Check the chat and queue before restoring it to avoid a duplicate.",14,MUTED,false));
                gap(body,10);
            }
            JSONArray files=full.optJSONArray("attachments");
            if (files!=null && files.length()>0) {
                new EditFiles(chat,full,body,false,item).render();
            }
            fill(body,label(full.optString("text"),16,TEXT,false));
            ScrollView scroll=new ScrollView(MainActivity.this);
            scroll.addView(body);
            AlertDialog dialog=new AlertDialog.Builder(MainActivity.this)
                .setTitle(recovery?"Recovery copy":"Queued message").setView(scroll).setPositiveButton("Done",null).create();
            gap(body,14);
            if (recovery) {
                fill(body,button("Restore to queue",GREEN,WHITE,()->{
                    dialog.dismiss(); queueRequest(chat,item,"restore","","");
                }));
            } else {
                if (full.has("draft")) fill(body,button("Edit",FAINT,TEXT,()->{
                    dialog.dismiss();
                    new QueueDraft(chat,item,full);
                }));
                if (!turn.isEmpty() && turn.equals(chat.turn) && chat.directInput) {
                    gap(body,6);
                    fill(body,button("Steer",GREEN,WHITE,()->{
                        dialog.dismiss(); queueRequest(chat,item,"steer",full.optString("text").trim().isEmpty()?"Queued attachment":full.optString("text"),turn);
                    }));
                }
            }
            gap(body,6);
            fill(body,button(recovery?"Discard copy":"Cancel queued message",0xffffefec,0xffa52820,()->{
                dialog.dismiss();
                new AlertDialog.Builder(MainActivity.this).setTitle(recovery?"Discard recovery copy?":"Remove queued message?")
                    .setNegativeButton("Keep",null).setPositiveButton(recovery?"Discard":"Remove",
                        (d,w)->queueRequest(chat,item,recovery?"discard":"cancel","","")).show();
            }));
            dialog.show();
        }

        FollowUps(Chat owner) {
            super(MainActivity.this);
            this.owner=owner;
            setDivider(null);
            setPadding(0,0,0,dp(6));
            setAdapter(bubbles);
            setVisibility(GONE);
        }

        @Override protected void onMeasure(int width, int height) {
            int max=Math.min(dp(180),MeasureSpec.getSize(height)/3);
            super.onMeasure(width,MeasureSpec.makeMeasureSpec(max,MeasureSpec.AT_MOST));
        }

        @Override protected void onSizeChanged(int w, int h, int oldW, int oldH) {
            super.onSizeChanged(w,h,oldW,oldH);
            // Keep the next message visible when the keyboard changes the available height.
            if (h!=oldH && getFirstVisiblePosition()==0) showNext();
        }

        void showNext() {
            post(() -> { if (!entries.isEmpty()) setSelection(0); });
        }

        void update(String id,JSONArray queue) {
            String next=queue==null?"":queue.toString();
            if (thread.equals(id) && signature.equals(next)) return;
            thread=id; signature=next;
            entries.clear();
            // Preserve desktop execution order from top to bottom.
            if (queue!=null) for(int i=0;i<queue.length();i++) {
                JSONObject entry=queue.optJSONObject(i);
                if (entry!=null) entries.add(entry);
            }
            bubbles.notifyDataSetChanged();
            setVisibility(entries.isEmpty()?GONE:VISIBLE);
            if (!entries.isEmpty()) showNext();
        }
    }

    private static final class ReplyFooter {
        final String turn;
        final View bar;
        ReplyFooter(String turn,View bar) { this.turn=turn; this.bar=bar; }

        boolean visible(ListView list,View row) {
            int center=row.getTop()+bar.getTop()+bar.getHeight()/2;
            return bar.isShown() && bar.getHeight()>0 && center>=list.getPaddingTop()
                && center<list.getHeight()-list.getPaddingBottom();
        }
    }

    private record PendingMessage(JSONObject row,List<Attachment> files) {}

    private class Chat extends PagedScreen {
        final Markdown markdown=new Markdown(MainActivity.this);
        final View jump=icon("latest","Jump to latest",TEXT,this::jumpToLatest);
        boolean following=true, scrolling;
        int alignmentPasses, scrollVersion;
        final FollowUps followUps = new FollowUps(this);
        final LinkedHashMap<String,PendingMessage> pendingMessages;

        void messageAccepted(String client,String expected,String text,List<Attachment> attached) {
            sending=false;
            showPendingMessage(client,expected,text,attached);
            buttons();
            if (current!=this) return;
            if (!subscribed() || !online) later(150);
            else historyStep();
            if (expected.isEmpty()) checkSendEcho(client,actionVersion,0);
        }

        // Leave time for the desktop's 1.5s settle update. Retry only reads,
        // and only while this send still lacks an echo on an idle page.
        void checkSendEcho(String client,int version,int attempt) {
            if (attempt>=3 || !pendingMessages.containsKey(client) || !isIdle()) return;
            main.postDelayed(()->{
                if (current!=this || !foreground || version!=actionVersion || legacy ||
                        !pendingMessages.containsKey(client) || !isIdle()) return;
                if (!sending && !loading && !selectingMessage()) refresh();
                checkSendEcho(client,version,attempt+1);
            },2000L << attempt);
        }

        void showPendingMessage(String client,String expected,String text,List<Attachment> attached) {
            showPendingMessage(client,expected,text,attached,null);
        }

        void showPendingMessage(String client,String expected,String text,List<Attachment> attached,JSONArray replies) {
            if (client.isEmpty()) return;
            // Project an ordinary user bubble without changing the server history or its cursor.
            Map<String,Object> fields=new HashMap<>();
            if (replies!=null) fields.put("questionReplies",replies);
            fields.put("role","user");
            fields.put("sourceTurn",expected);
            fields.put("text",text);
            fields.put("id","pending:"+client);
            fields.put("pendingMessage",client);
            JSONObject row=new JSONObject(fields);
            pendingMessages.put(client,new PendingMessage(row,attached));
            refreshPendingMessages();
        }

        void refreshPendingMessages() {
            rebuildRows();
            rows.notifyDataSetChanged();
            if (following && !scrolling) list.setSelection(list.getCount()-1);
        }

        void projectPendingMessages() {
            if (pendingMessages.isEmpty()) return;
            for (JSONObject row:history) {
                if (!"user".equals(row.optString("role"))) continue;
                String client=row.optString("clientId");
                PendingMessage pending=pendingMessages.get(client);
                if (pending!=null && (pending.row().optString("sourceTurn").isEmpty() ||
                        pending.row().optString("sourceTurn").equals(row.optString("sourceTurn"))))
                    pendingMessages.remove(client);
            }
            for (PendingMessage pending:pendingMessages.values()) {
                String source=pending.row().optString("sourceTurn");
                // A new turn has no ID at send time. Its client ID survives compaction.
                if (source.isEmpty()) {
                    rows.data.add(pending.row());
                    continue;
                }
                int at=rows.data.size();
                while (at>0 && !source.equals(rows.data.get(at-1).optString("sourceTurn"))) at--;
                if (at>0 || source.equals(turn)) rows.data.add(at==0?rows.data.size():at,pending.row());
            }
        }

        final Questions questions=new Questions(MainActivity.this,this::answer);

        final ChatAccess access=new ChatAccess(MainActivity.this,this::accessRequest);

        void accessRequest(String path,JSONObject request) {
            Pc host=pc;
            network.execute(()->{
                String failure=null;
                JSONObject result=null;
                try { result=host.post(path,this instanceof NewChat?request:request.put("id",id)); }
                catch(Exception e) {failure=error(e);}
                JSONObject response=result;
                String message=failure;
                main.post(()->{
                    if(current!=this || host!=pc || !foreground)return;
                    access.complete(path,request,response,message);
                    if(!(this instanceof NewChat) && (path.equals("/approval") || !request.optString("action").isEmpty())) later(0);
                });
            });
        }

        void answer(JSONObject request) {
            Pc host=pc;
            JSONArray replies=questions.pendingReplies(request);
            network.execute(()->{
                String failure=null;
                try { host.post("/answer",request.put("id",id)); }
                catch(Exception e) {failure=error(e);}
                String result=failure;
                main.post(()->{
                    answerResult(request,replies,result);
                });
            });
        }

        void answerResult(JSONObject request,JSONArray replies,String failure) {
            String source=request.optString("turnId");
            if (failure==null && replies!=null) {
                StringJoiner text=new StringJoiner("\n\n");
                for (int i=0;i<replies.length();i++) {
                    JSONObject pair=replies.optJSONObject(i);
                    text.add(pair.optString("question")+"\n"+pair.optString("answer"));
                }
                showPendingMessage(request.optString("requestId"),source,text.toString(),Collections.emptyList(),replies);
            }
            questions.result(source+"/"+request.optString("itemId"),failure);
            if (current==this && foreground) later(0);
        }
        final ArrayList<Attachment> files;
        final LinearLayout fileBar=box(true);
        final View mic=icon("mic","Dictate",TEXT,this::dictate);
        boolean canDictate() {
            return current==this && foreground && online && directInput && editor==null && !sending && !reading;
        }
        void dictate() {
            if(!canDictate()) { toast("Connect to your computer before dictating.");return; }
            if(vault.chatGPTDictation(pc)==null) {
                Pc host=pc;
                chooseDictation(host,online->{
                    if(pc!=host || current!=this)return;
                    vault.setDictation(host,online);
                    if(canDictate())dictate();
                });
                return;
            }
            if(checkSelfPermission(android.Manifest.permission.RECORD_AUDIO)!=0) {
                microphoneRequest=this;
                requestPermissions(new String[]{android.Manifest.permission.RECORD_AUDIO},43);
                return;
            }
            Pc host=pc;
            cancelDictation();
            String target=this instanceof NewChat ? UUID.randomUUID().toString() : id;
            dictation=new Dictation(MainActivity.this,network,host,target,draft,()->host==pc && canDictate(),
                    composer,isIdle()?()->{if(isIdle() && send.isEnabled()) submit("send","");}:null);
        }

        final View attach=icon("attach","Attach files and images",TEXT,this::chooseAttachment);
        boolean reading;
        void chooseAttachment() {
            if (!supportsFiles && this instanceof NewChat) {
                toast("Checking new chat support. Try again or update CoDirex on the computer.");
                loadModelLabel();
                return;
            }
            String message=ChatState.attachmentNotice(supportsFiles,online,loading);
            if (message!=null) {toast(message);return;}
            if (files.size()>=4) {toast("Select up to four files.");return;}
            attachmentMenu(attach,null);
        }
        void attachmentMenu(View anchor,EditFiles queue) {
            LinearLayout panel=box(false);
            padding(panel,4,4);
            int width=Math.min(dp(216),anchor.getRootView().getWidth());
            PopupWindow menu=new PopupWindow(panel,width,WRAP,true);
            // Keep Back and outside taps on the menu without taking the editor's IME connection.
            menu.setInputMethodMode(PopupWindow.INPUT_METHOD_NOT_NEEDED);
            menu.setBackgroundDrawable(getDrawable(R.drawable.popup_background));
            menu.setElevation(dp(10));
            menu.setOutsideTouchable(true);
            menu.setAnimationStyle(R.style.AttachmentPopup);
            for(boolean photos:new boolean[]{true,false}) {
                LinearLayout row=fill(panel,box(true));
                padding(row,14,10);
                row.setMinimumHeight(dp(50));
                add(row,icon(photos?"photos":"file",null,TEXT,null),dp(24),dp(24),0);
                gap(row,12);
                flex(row,label(photos?"Photos & videos":"Files",16,TEXT,true));
                clickable(row,Color.TRANSPARENT,12,()->{
                    menu.dismiss();
                    if(queue==null || queue.active()) pick(photos,queue);
                });
            }
            panel.measure(View.MeasureSpec.makeMeasureSpec(width,View.MeasureSpec.EXACTLY),
                View.MeasureSpec.makeMeasureSpec(0,View.MeasureSpec.UNSPECIFIED));
            int height=panel.getMeasuredHeight();
            menu.setHeight(height);
            // The dropdown offset starts at the bottom edge of the anchor.
            menu.showAsDropDown(anchor,0,-anchor.getHeight()-height-dp(8),Gravity.START);
        }
        void pick(boolean photos,EditFiles queue) {
            int remaining=4-(queue==null?files.size():queue.count());
            if (remaining<=0 || reading || sending || current!=this) return;
            picking=this; pickingEdit=queue;
            try {
                if (photos) {
                    // An unfiltered system photo picker supports mixed image/video selection.
                    Intent media=new Intent(MediaStore.ACTION_PICK_IMAGES);
                    if (remaining>1) media.putExtra(MediaStore.EXTRA_PICK_IMAGES_MAX,remaining);
                    try {startActivityForResult(media,41);}
                    catch(android.content.ActivityNotFoundException unavailable) {
                        picking=null; pickingEdit=null;
                        new AlertDialog.Builder(MainActivity.this).setTitle("Choose media")
                            .setItems(new String[]{"Photos","Videos"},(dialog,index)->pickGallery(index==1,queue))
                            .show();
                    }
                } else {
                    startActivityForResult(new Intent(Intent.ACTION_OPEN_DOCUMENT).setType("*/*")
                        .addCategory(Intent.CATEGORY_OPENABLE).putExtra(Intent.EXTRA_ALLOW_MULTIPLE,remaining>1),41);
                }
            } catch(android.content.ActivityNotFoundException ex) {
                picking=null; pickingEdit=null;
                toast("No file picker available.");
            }
        }
        void pickGallery(boolean video,EditFiles queue) {
            int count=queue==null?files.size():queue.count();
            if (current!=this || reading || sending || count>=4) return;
            Intent gallery=new Intent(Intent.ACTION_PICK)
                .setDataAndType(video?MediaStore.Video.Media.EXTERNAL_CONTENT_URI:MediaStore.Images.Media.EXTERNAL_CONTENT_URI,
                    video?"video/*":"image/*")
                .putExtra(Intent.EXTRA_ALLOW_MULTIPLE,count<3);
            picking=this; pickingEdit=queue;
            try { startActivityForResult(gallery,41); }
            catch(android.content.ActivityNotFoundException unavailable) {
                picking=null; pickingEdit=null;
                toast("No gallery available. Try Files.");
            }
        }
        String fileInfo(Attachment f) {
            return f.kind+(f.size<0?"":" · "+android.text.format.Formatter.formatShortFileSize(MainActivity.this,f.size));
        }

        void previewFile(Attachment f) {
            if (f.image || f.video) {
                PhotoViewer.open(MainActivity.this,f.name,f.video,null,network,()->f.preview(getContentResolver(),2560));
                return;
            }
            LinearLayout area=box(false);
            padding(area,20,12);
            TextView name=label(f.name,16,TEXT,true);
            name.setMaxLines(3); name.setEllipsize(TextUtils.TruncateAt.END);
            fill(area,name); gap(area,4);
            fill(area,label(fileInfo(f)+(f.pdf?" · Page 1":""),13,MUTED,false));
            gap(area,12);
            TextView status=fill(area,label("Loading preview…",14,MUTED,false));
            AlertDialog dialog=new AlertDialog.Builder(MainActivity.this).setView(area)
                .setPositiveButton("Done",null).show();
            network.execute(()->{
                Bitmap bitmap=null;
                String text=null;
                try {
                    bitmap=f.preview(getContentResolver(),1440);
                    if (bitmap==null) text=f.excerpt(getContentResolver());
                } catch(Exception ignored) { }
                Bitmap image=bitmap;
                String excerpt=text;
                main.post(()->{
                    if (!dialog.isShowing() || current!=this) return;
                    int height=Math.min(dp(420),root.getHeight()/2);
                    if (image!=null) {
                        status.setVisibility(View.GONE);
                        ImageView photo=add(area,new ImageView(MainActivity.this),FULL,height,0);
                        photo.setImageBitmap(image);
                        photo.setContentDescription(f.name);
                    } else if (excerpt!=null) {
                        status.setVisibility(View.GONE);
                        ScrollView scroll=add(area,new ScrollView(MainActivity.this) {
                            @Override protected void onMeasure(int w,int h) {
                                super.onMeasure(w,MeasureSpec.makeMeasureSpec(height,MeasureSpec.AT_MOST));
                            }
                        },FULL,WRAP,0);
                        TextView content=label(excerpt,14,TEXT,false);
                        content.setTypeface(Typeface.MONOSPACE);
                        scroll.addView(content);
                    } else status.setText("No preview available.");
                });
            });
        }

        LinearLayout attachmentCard(LinearLayout bar,int width,String name,Runnable action) {
            FrameLayout slot=add(bar,new FrameLayout(MainActivity.this),WRAP,dp(94),0);
            LinearLayout card=box(true);
            FrameLayout.LayoutParams layout=new FrameLayout.LayoutParams(width,dp(78));
            layout.topMargin=dp(8);
            layout.setMarginEnd(dp(ATTACHMENT_GAP_DP));
            slot.addView(card,layout);
            if(action!=null) {
                TextView remove=label("×",19,WHITE,true);
                remove.setGravity(Gravity.CENTER);
                remove.setContentDescription("Remove "+name);
                clickable(remove,TEXT,14,action);
                slot.addView(remove,new FrameLayout.LayoutParams(dp(28),dp(28),Gravity.TOP|Gravity.END));
                slot.addOnLayoutChangeListener((v,l,t,r,b,ol,ot,or,ob)->{
                    Rect hit=new Rect(); remove.getHitRect(hit);
                    hit.inset(-dp(8),-dp(8));
                    slot.setTouchDelegate(new TouchDelegate(hit,remove));
                });
            }
            return card;
        }

        final android.util.LruCache<String,Attachment> cards=new android.util.LruCache<>(12);

        Attachment document(JSONObject item,int index,String name,boolean queued) {
            String id=item.optString("id"), reference=item.optString(queued?"revision":"sourceTurn");
            JSONObject docs=item.optJSONObject("documents");
            long size=docs==null?-1:docs.optLong(Integer.toString(index),-1);
            if(size<0) return new Attachment(name,-1,null);
            String key=queued+"/"+id+"/"+reference+"/"+index+"/"+size+"/"+name;
            Attachment cached=cards.get(key);
            if(cached!=null) return cached;
            Attachment card=Attachment.stored(pc,this.id,item,index,name,queued);
            cards.put(key,card);
            return card;
        }

        LinearLayout attachmentRow(LinearLayout parent) {
            HorizontalScrollView scroll=add(parent,new HorizontalScrollView(MainActivity.this),WRAP,WRAP,0);
            scroll.setHorizontalScrollBarEnabled(false);
            LinearLayout strip=box(true);
            scroll.addView(strip,WRAP,WRAP);
            return strip;
        }

        void attachmentStrip(LinearLayout parent,JSONObject item,JSONArray names,CardLayout layout) {
            LinearLayout strip=attachmentRow(parent);
            for(int n=0;n<names.length();n++) {
                if(n>0) gap(strip,ATTACHMENT_GAP_DP);
                storedCard(strip,item,n,names.optString(n,"File"),layout==CardLayout.BUBBLE,layout,null);
            }
        }

        void storedCard(LinearLayout bar,JSONObject item,int index,String name,boolean queued,CardLayout layout,Runnable remove) {
            // Viewed files and videos use their original slots. User photos use photo ordinals.
            boolean video=mediaIndex(item,"videos",index)>=0;
            int media=video || layout==CardLayout.ACTIVITY?index:mediaIndex(item,"photos",index);
            Attachment f=media<0?document(item,index,name,queued):new Attachment(name,-1,null);
            Pc host=pc;
            fileCard(bar,f,remove,layout,media<0?null:card->{
                TextView fallback=single(f.kind,11,GREEN,true);
                fallback.setGravity(Gravity.CENTER);
                fallback.setTooltipText(name);
                thumbnails.add(MainActivity.this,card,host,id,item.optString(queued?"revision":"sourceTurn"),
                    item.optString("id"),media,name,queued,video,fallback,layout==CardLayout.ACTIVITY,layout==CardLayout.EDITOR);
            });
        }

        void fileCard(LinearLayout bar,Attachment f,Runnable action,CardLayout layout,Consumer<LinearLayout> storedMedia) {
            boolean compact=layout==CardLayout.BUBBLE;
            boolean editorCard=layout==CardLayout.EDITOR;
            boolean media=storedMedia!=null || f.image || f.video;
            int cardWidth=storedMedia!=null?WRAP:dp(media?78:compact?172:210);
            LinearLayout card=editorCard?attachmentCard(bar,cardWidth,f.name,action):
                add(bar,box(true),cardWidth,media?WRAP:dp(compact?48:78),0);
            if(storedMedia!=null) {
                storedMedia.accept(card);
                return;
            }
            View slot=(View)card.getParent();
            card.setGravity(Gravity.CENTER_VERTICAL);
            clickable(card,FAINT,14,()->previewFile(f));
            card.setClipToOutline(true);
            card.setContentDescription("Preview "+f.name+", "+fileInfo(f));
            if (!media) padding(card,compact?6:10,compact?3:8);
            FrameLayout tile=add(card,new FrameLayout(MainActivity.this),dp(media?78:compact?34:46),dp(media?78:compact?42:54),0);
            tile.setBackground(shape(PALE,9,0)); tile.setClipToOutline(true);
            TextView kind=single(f.kind,11,GREEN,true);
            kind.setGravity(Gravity.CENTER);
            tile.addView(kind,FULL,FULL);
            if (media || f.pdf) network.execute(()->{
                try {
                    Bitmap thumb=f.preview(getContentResolver(),320);
                    if (thumb!=null) main.post(()->{
                        if (current!=this || card.getParent()!=slot || (editorCard && slot.getParent()!=bar)) return;
                        ImageView image=new ImageView(MainActivity.this);
                        image.setScaleType(media?ImageView.ScaleType.CENTER_CROP:ImageView.ScaleType.FIT_CENTER);
                        image.setImageBitmap(thumb);
                        if (media) {
                            int width=Math.round(dp(78)*Thumbnails.ratio(thumb));
                            card.getLayoutParams().width=width;
                            tile.getLayoutParams().width=width;
                            card.requestLayout();
                        }
                        tile.removeAllViews(); tile.addView(image,FULL,FULL);
                        if (f.video) PhotoViewer.videoBadge(MainActivity.this,tile,true);
                    });
                } catch(Exception ignored) { /* Retain the type badge for unreadable thumbnails. */ }
            });
            if (!media) {
                gap(card,10);
                LinearLayout details=flex(card,box(false));
                TextView title=fill(details,single(f.name,14,TEXT,true));
                title.setEllipsize(TextUtils.TruncateAt.MIDDLE);
                if(f.size>=0) {
                    gap(details,compact?0:4);
                    fill(details,single(fileInfo(f),12,MUTED,false));
                }
                details.setGravity(Gravity.CENTER_VERTICAL);
            }
        }

        void showFiles() {
            fileBar.removeAllViews();
            for(Attachment f:files) fileCard(fileBar,f,()->{
                if (!sending) {files.remove(f);showFiles();buttons();}
            },CardLayout.EDITOR,null);
            updateComposerVisibility();
        }
        final String id;
        String turn="", next="", mode="";
        boolean directInput=true;
        boolean sending, submittingEdit, desktopAllowsEdit, online, reloadHistory, historyLoaded, turnPaging;
        String head="", resumable="", stopping="", receipt="";
        boolean supportsFiles,videoFrames,photoPreviews,documentPreviews;
        String marked="", attempted="";
        boolean retryRead;
        final Set<String> drawnReplies=new HashSet<>();
        void checkRead() {
            if (current!=this || !foreground || !resumed || pc==null || !hasWindowFocus()
                || !list.isShown() || list.getWindowVisibility()!=View.VISIBLE) return;
            boolean shared=online && !scrolling && !selectingMessage() && !head.isEmpty()
                && (!head.equals(marked) || (!receipt.isEmpty() && !receipt.equals(attempted))) && atBottom();
            boolean visible=false,checked=false;
            for (int i=list.getChildCount()-1;i>=0;i--) {
                View row=list.getChildAt(i);
                if (!(row.getTag() instanceof ReplyFooter footer) || footer.turn.isEmpty()) continue;
                String source=footer.turn;
                boolean latest=shared && head.equals(source);
                if (!latest && drawnReplies.contains(source)) continue;
                if (!checked) {
                    if (!getSystemService(PowerManager.class).isInteractive()
                        || getSystemService(android.app.KeyguardManager.class).isKeyguardLocked()) return;
                    checked=true;
                }
                if (!drawnReplies.contains(source) && footer.visible(list,row)) {
                    Alerts.replySeen(MainActivity.this,pc,id,source);
                    drawnReplies.add(source);
                }
                if (latest && row.isShown() && row.getBottom()>list.getPaddingTop()
                    && row.getBottom()<=list.getHeight()-list.getPaddingBottom()+1) visible=true;
            }
            if (!visible) return;
            String rev=receipt, target=head;
            if (!target.equals(marked)) {
                marked=target;
                if (drawnReplies.add(target)) Alerts.replySeen(MainActivity.this,pc,id,target);
            }
            if (rev.isEmpty() || rev.equals(attempted)) return;
            attempted=rev;
            Pc host=pc;
            network.execute(()->{
                try {
                    host.post("/read",new JSONObject().put("id",id).put("turnId",target).put("revision",rev));
                } catch(Exception ignored) {
                    main.post(()->{if (rev.equals(attempted) && target.equals(head)) { retryRead=true; later(3500); }});
                }
            });
        }
        final LinearLayout actions=box(true), workingActions=box(true);
        final LinearLayout composer=box(false), input=box(true), settingsRow=box(true);
        final TextView modelButton=single("",13,GREEN,true);
        ModelPicker.Choice desktopChoice;
        String provider="";
        JSONArray modelOptions;
        int catalogVersion;

        void setProvider(String next) {
            if (!provider.equals(next)) {
                provider=next;
                modelOptions=null;
                catalogVersion++;
            }
            if (!next.equals(overrideProviders.getOrDefault(id,next))) {
                turnSettings.remove(id);
                overrideProviders.remove(id);
            }
        }

        void acceptModels(JSONArray models) {
            modelOptions=models;
            ModelPicker.Choice saved=turnSettings.get(id);
            if (saved!=null && models!=null && ModelPicker.match(models,saved.model())==null) {
                turnSettings.remove(id);
                overrideProviders.remove(id);
                toast("The selected model is unavailable. Using desktop settings.");
            }
        }

        JSONObject modelRequest(String project) throws JSONException {
            return this instanceof NewChat ? new JSONObject().put("action","new").put("projectId",project)
                    : new JSONObject().put("id",id);
        }
        void loadModelLabel() {
            Pc host=pc;
            String project=drafts.getOrDefault("newProject","");
            int version=++catalogVersion;
            network.execute(()->{
                try {
                    JSONObject result=host.post("/models",modelRequest(project));
                    main.post(()->{
                        if(current!=this || host!=pc || version!=catalogVersion) return;
                        if(this instanceof NewChat) {
                            supportsFiles=true;
                            documentPreviews=result.optBoolean("documentPreviews");
                            photoPreviews=result.optBoolean("photoPreviews");
                            setProvider(result.optString("modelProvider"));
                            desktopChoice=ModelPicker.desktop(result.optJSONObject("desktopSettings"));
                        } else if(!provider.equals(result.optString("modelProvider"))) return;
                        acceptModels(result.optJSONArray("models"));
                        updateModelButton();
                    });
                } catch(Exception ignored) { /* Keep the thread's own model name until the picker retries. */ }
            });
        }
        void updateModelButton() {
            if (modelButton.isEnabled()) ModelPicker.render(modelButton,ModelPicker.display(turnSettings.getOrDefault(id,desktopChoice),modelOptions));
        }

        boolean applyingModel;
        void applyChoice(Pc host, String project, JSONObject catalog, ModelPicker.Choice choice) {
            if(applyingModel) return;
            if(choice==null || !catalog.optBoolean("applySelection")) {
                if(choice==null) {turnSettings.remove(id);overrideProviders.remove(id);}
                else {turnSettings.put(id,choice);overrideProviders.put(id,provider);}
                updateModelButton();
                return;
            }
            boolean creating=this instanceof NewChat;
            if(creating && !project.equals(drafts.getOrDefault("newProject",""))) return;
            final JSONObject payload;
            try {
                payload=modelRequest(project).put("action",creating?"new":"select")
                    .put("requestId",UUID.randomUUID().toString())
                    .put("revision",catalog.getString("selectionRevision"))
                    .put("settings",choice.payload()).put("settingsProvider",provider);
            } catch(JSONException e) {toast(error(e));return;}
            String selectedProvider=provider;
            applyingModel=true;
            modelButton.setEnabled(false);
            modelButton.setAlpha(.6f);
            ++catalogVersion;
            network.execute(()->{
                JSONObject result=null;
                String failure=null;
                try { result=host.post("/models/apply",payload); }
                catch(Exception e) {failure=error(e);}
                JSONObject saved=result;
                String message=failure;
                main.post(()->{
                    applyingModel=false;
                    if(current!=this || host!=pc) return;
                    modelButton.setEnabled(!sending);
                    modelButton.setAlpha(1f);
                    if(!provider.equals(selectedProvider) || creating && !project.equals(drafts.getOrDefault("newProject",""))) return;
                    if(saved==null) {
                        toast(message);
                        if(creating) loadModelLabel(); else refresh();
                        return;
                    }
                    if(creating) {
                        turnSettings.put(id,choice);
                        overrideProviders.put(id,provider);
                    } else {
                        turnSettings.remove(id);
                        overrideProviders.remove(id);
                    }
                    desktopChoice=choice;
                    updateModelButton();
                    if(saved.has("warning")) toast(saved.optString("warning"));
                    if(!creating) refresh();
                });
            });
        }

        void placeModelButton(LinearLayout row) {
            if (modelButton.getParent() instanceof ViewGroup parent) parent.removeView(modelButton);
            boolean editing=row!=settingsRow;
            flex(row,modelButton);
            modelButton.setSingleLine(!editing);
            if (editing) modelButton.setMaxLines(2);
            padding(modelButton,editing?6:12,6);
            modelButton.setGravity((editing?Gravity.START:Gravity.END)|Gravity.CENTER_VERTICAL);
            modelButton.setMinHeight(dp(40));
            clickable(modelButton,editing?PALE:WHITE,20,this::chooseSettings);
        }

        void chooseSettings() {
            if(applyingModel) return;
            LinearLayout openedFrom=editor;
            Pc host=pc;
            String project=drafts.getOrDefault("newProject","");
            int version=++catalogVersion;
            modelButton.setEnabled(false);
            modelButton.setAlpha(.6f);
            network.execute(()->{
                JSONObject result=null;
                String failure=null;
                try { result=host.post("/models",modelRequest(project)); }
                catch(Exception e) { failure=error(e); }
                JSONObject catalog=result;
                String message=failure;
                main.post(()->{
                    if(current!=this || host!=pc) return;
                    modelButton.setEnabled(true);
                    modelButton.setAlpha(1f);
                    if(version!=catalogVersion || openedFrom!=editor) { updateModelButton();return; }
                    if(catalog!=null) {
                        if(this instanceof NewChat) {supportsFiles=true; documentPreviews=catalog.optBoolean("documentPreviews"); photoPreviews=catalog.optBoolean("photoPreviews");}
                        setProvider(catalog.optString("modelProvider"));
                        acceptModels(catalog.optJSONArray("models"));
                        if (catalog.has("desktopSettings")) desktopChoice=ModelPicker.desktop(catalog.optJSONObject("desktopSettings"));
                        else if (!catalog.optString("current").isEmpty()) {
                            String model=catalog.optString("current");
                            desktopChoice=new ModelPicker.Choice(model,model,"","","");
                        }
                    }
                    updateModelButton();
                    if(!foreground) return;
                    if(catalog!=null) {
                        try {
                            String selectedProvider=provider;
                            new ModelPicker(MainActivity.this,catalog,turnSettings.getOrDefault(id,desktopChoice),choice->{
                                if(current!=this || host!=pc || openedFrom!=editor) return;
                                if(!provider.equals(selectedProvider)) {toast("The provider changed. Choose the model again.");return;}
                                applyChoice(host,project,catalog,choice);
                            });
                            return;
                        } catch(JSONException invalid) { toast(error(invalid)); }
                    } else toast(message);
                    if(turnSettings.containsKey(id)) new AlertDialog.Builder(MainActivity.this)
                        .setMessage("Models unavailable. Return to desktop settings for this chat?")
                        .setNegativeButton("Cancel",null).setPositiveButton("Use desktop",(d,w)->{
                            if(current==this && host==pc && openedFrom==editor) { turnSettings.remove(id); overrideProviders.remove(id); updateModelButton(); }
                        }).show();
                });
            });
        }
        boolean isIdle() {
            return turn.isEmpty() && (mode.equals("idle") || mode.equals("notLoaded"));
        }
        int actionVersion;
        final ListView list = configureList(new ListView(MainActivity.this) {
            @Override protected void dispatchDraw(Canvas canvas) {
                super.dispatchDraw(canvas);
                // Commit locally in this frame, before Home can invalidate a posted callback.
                checkRead();
            }
        });
        final LinearLayout liveChanges=box(false);
        String changeKey="";
        final ProgressLine progress=new ProgressLine(MainActivity.this,"Thinking");
        ChatState.Activity activity=ChatState.Activity.NONE;
        void updateProgress(JSONObject page) {
            activity=ChatState.activity(page);
            progress.update(activity.compacting(),activity.footer());
        }
        String suggestion="";
        final EditText draft = field("Message Codex",true);

        boolean canSuggest() {
            return online && isIdle() && !sending && !reading && editor==null && directInput
                    && !head.isEmpty() && !head.equals(workspace.sentFromHead.get(id))
                    && files.isEmpty() && !suggestion.isEmpty();
        }
        final TextView heading, subtitle;
        TextView steer, queue, hint;
        final TextView reconnectButton=button("Reconnect",0,GREEN,this::retryChat);
        void retryChat() {
            if (current!=this || online || sending) return;
            notice("");
            subtitle.setText("Reconnecting…");
            subtitle.setTextColor(MUTED);
            retryConnection();
        }
        View send, turnButton;
        final Set<String> expanded = new HashSet<>();
        final Set<String> groups = new HashSet<>();
        final ArrayList<JSONObject> history=new ArrayList<>();
        final Map<String,List<JSONObject>> tools=new HashMap<>();

        void toolRow(LinearLayout wrap,JSONObject msg) {
            String key=msg.optString("id");
            String text=ChatState.toolLabel(msg);
            boolean running=activity.running(msg);
            TextView action=running?new ProgressLine(MainActivity.this,"›  "+ChatState.runningLabel(msg))
                :label("›  "+text,13,MUTED,false);
            action.setTextSize(13);
            if (running && expanded.contains(key)) {
                action.setMaxLines(Integer.MAX_VALUE);
                action.setEllipsize(null);
            }
            action.setTypeface(Typeface.MONOSPACE);
            if (!expanded.contains(key)) {
                action.setMaxLines(1);
                action.setEllipsize(TextUtils.TruncateAt.END);
            }
            clickable(action,FAINT,10,() -> {
                if (!expanded.add(key)) expanded.remove(key);
                rows.notifyDataSetChanged();
            });
            padding(action,12,10);
            fill(wrap,action);
        }

        final Set<String> openActivity=new HashSet<>();
        Map<String,String> activityOwners=Collections.emptyMap();

        final Map<JSONObject,List<JSONObject>> strips=new IdentityHashMap<>();
        void activityCaption(LinearLayout wrap,int i,String title,boolean live,int bottom) {
            TextView caption=live?new ProgressLine(MainActivity.this,title)
                :label(title,14,MUTED,false);
            caption.setMaxLines(1);
            caption.setEllipsize(TextUtils.TruncateAt.END);
            int above=i>0 && "tool".equals(rows.data.get(i-1).optString("role"))?10:0;
            caption.setPadding(dp(2),dp(above),dp(2),dp(bottom));
            fill(wrap,caption);
        }
        void rebuildRows() {
            List<JSONObject> grouped=TurnActivity.galleries(history,strips);
            List<JSONObject> visible=TurnActivity.visible(grouped,openActivity,activityOwners);
            rows.data.clear(); tools.clear();
            for (int i=0;i<visible.size();) {
                JSONObject first=visible.get(i++);
                rows.data.add(first);
                String source=first.optString("sourceTurn");
                if (!"tool".equals(first.optString("role")) || source.isEmpty()) continue;
                int start=i-1;
                while (i<visible.size() && ChatState.sameGroup(first,visible.get(i))) i++;
                if (i-start>1) {
                    List<JSONObject> batch=new ArrayList<>(visible.subList(start,i));
                    String id=first.optString("id");
                    for (JSONObject tool:batch) if (groups.contains(tool.optString("id"))) groups.add(id);
                    tools.put(id,batch);
                }
            }
            projectPendingMessages();
        }
        static final int REPLY_TOP_DP=2, MESSAGE_EDGE_DP=12;
        final Rows rows = new Rows() {
            // Keep the focused editor attached when IME insets resize the list.
            @Override public int getViewTypeCount() { return 2; }
            @Override public int getItemViewType(int i) {
                return editing(getItem(i))?1:0;
            }
            @Override public View getView(int i, View old, ViewGroup parent) {
                JSONObject msg = getItem(i);
                if (editing(msg)) return editor;
                String role=msg.optString("role"), text=msg.optString("text");
                boolean beforeUser=i+1<getCount() && "user".equals(getItem(i+1).optString("role"));
                LinearLayout wrap=box(false);
                switch (role) {
                    case "media" -> {
                        wrap.setPadding(dp(6),dp(6),dp(6),dp(beforeUser?MESSAGE_EDGE_DP:6));
                        HorizontalScrollView scroll=fill(wrap,new HorizontalScrollView(MainActivity.this));
                        LinearLayout strip=box(true);
                        scroll.addView(strip,WRAP,WRAP);
                        for(JSONObject media:strips.get(msg)) {
                            JSONArray names=media.optJSONArray("attachments");
                            if(names==null) continue;
                            for(int n=0;n<names.length();n++) {
                                if(strip.getChildCount()>0) gap(strip,ATTACHMENT_GAP_DP);
                                storedCard(strip,media,n,names.optString(n),false,CardLayout.ACTIVITY,null);
                            }
                        }
                    }
                    case "activity" -> {
                        String source=msg.optString("sourceTurn");
                        boolean open=openActivity.contains(source);
                        TextView toggle=label(open?"⌄  Hide activity":"›  Show activity",14,GREEN,true);
                        wrap.setPadding(dp(6),dp(REPLY_TOP_DP),dp(6),dp(beforeUser?MESSAGE_EDGE_DP:REPLY_TOP_DP));
                        padding(toggle,12,12);
                        clickable(toggle,FAINT,12,()->{
                            int top=wrap.getTop()-list.getPaddingTop();
                            following=false;
                            if (!openActivity.add(source)) openActivity.remove(source);
                            rebuildRows();
                            notifyDataSetChanged();
                            list.setSelectionFromTop(i+list.getHeaderViewsCount(),top);
                        });
                        fill(wrap,toggle);
                    }
                    case "user" -> {
                        wrap.setGravity(Gravity.END);
                        wrap.setPadding(dp(34),dp(MESSAGE_EDGE_DP),dp(6),dp(MESSAGE_EDGE_DP));
                        View reply=Questions.replyBubble(MainActivity.this,msg.optJSONArray("questionReplies"));
                        int end=text.length();
                        while (end>0 && (Character.isWhitespace(text.charAt(end-1)) || Character.isSpaceChar(text.charAt(end-1)))) end--;
                        boolean hasBubble=reply!=null || end>0;
                        JSONArray attachments=msg.optJSONArray("attachments");
                        PendingMessage pending=pendingMessages.get(msg.optString("pendingMessage"));
                        boolean localFiles=pending!=null && !pending.files().isEmpty();
                        if (localFiles) {
                            LinearLayout strip=attachmentRow(wrap);
                            for (Attachment file:pending.files()) {
                                if (strip.getChildCount()>0) gap(strip,ATTACHMENT_GAP_DP);
                                fileCard(strip,file,null,CardLayout.MESSAGE,null);
                            }
                            gap(wrap,hasBubble?MESSAGE_EDGE_DP:5);
                        } else if (attachments!=null && attachments.length()>0) {
                            attachmentStrip(wrap,msg,attachments,CardLayout.MESSAGE);
                            gap(wrap,hasBubble?MESSAGE_EDGE_DP:5);
                        }
                        if (reply!=null) {
                            add(wrap,reply,WRAP,WRAP,0);
                            messageBar(wrap,msg,true);
                            break;
                        }
                        TextView bubble=label(text.substring(0,end),16,TEXT,false);
                        bubble.setBackground(shape(PALE,21,0)); padding(bubble,16,12);
                        selectableMessage(bubble);
                        if (end>0 || (attachments==null && !localFiles)) add(wrap,bubble,WRAP,WRAP,0);
                        messageBar(wrap,msg,true);
                    }
                    case "tool" -> {
                        wrap.setPadding(dp(6),dp(2),dp(6),dp(beforeUser?MESSAGE_EDGE_DP:2));
                        String key=msg.optString("id");
                        List<JSONObject> batch=tools.get(key);
                        boolean labelled=!msg.optString("activityGroup").isEmpty();
                        if (labelled) {
                            boolean current=!msg.optBoolean("browserComplete") && activity.ownsGroup(msg,batch);
                            String title=msg.optString(current?"activitySummary":"activityPast");
                            activityCaption(wrap,i,title,current && !activity.paused(),16);
                        }
                        if (batch==null) toolRow(wrap,msg);
                        else {
                            boolean open=groups.contains(key);
                            String title=(open?"⌄  ":"›  ")+batch.size()+" tool calls";
                            String latest="";
                            if (!labelled && !open) for(JSONObject child:batch)
                                if (activity.running(child)) latest=ChatState.runningLabel(child);
                            TextView summary=latest.isEmpty()?label(title,14,GREEN,true)
                                :new ProgressLine(MainActivity.this,title+" · "+latest);
                            padding(summary,12,12);
                            clickable(summary,FAINT,12,()->{
                                if (open) for(JSONObject m:batch) groups.remove(m.optString("id")); else groups.add(key);
                                notifyDataSetChanged();
                            });
                            fill(wrap,summary);
                            if(open) for(JSONObject child:batch){gap(wrap,4);toolRow(wrap,child);}
                        }
                    }
                    case "system" -> {
                        padding(wrap,8,10); fill(wrap,label(text,14,RED,false));
                    }
                    default -> {
                        if ("assistant".equals(role) && msg.optBoolean("browserComplete")) {
                            wrap.setPadding(dp(6),dp(2),dp(6),dp(beforeUser?MESSAGE_EDGE_DP:2));
                            activityCaption(wrap,i,text,false,2);
                            break;
                        }
                        boolean directReply=i>0 && "assistant".equals(role) && "user".equals(getItem(i-1).optString("role"));
                        wrap.setPadding(dp(8),dp(directReply?REPLY_TOP_DP:MESSAGE_EDGE_DP),dp(8),dp(MESSAGE_EDGE_DP));
                        markdown.render(wrap,text,target->{
                            if (current==Chat.this) documents.open(pc,id,msg.optString("sourceTurn"),msg.optString("id"),
                                msg.optBoolean("streaming"),target,network);
                        });
                        if (msg.optBoolean("finalReply")) {
                            String summary=msg.optString("heartbeatSummary");
                            if (!summary.isEmpty()) {
                                TextView caption=label(summary,14,MUTED,false);
                                caption.setPadding(0,dp(12),0,0);
                                fill(wrap,caption);
                            }
                            TurnDiff.addPill(MainActivity.this,wrap,msg.optJSONObject("changes"),pc,id,msg.optString("sourceTurn"),network,16);
                            messageBar(wrap,msg,false);
                        }
                    }
                }
                return wrap;
            }
        };

        Chat(JSONObject summary) { this(summary,false); }
        Chat(JSONObject summary,boolean creating) {
            super("Load earlier messages");
            id=creating?"newChat":summary.optString("id");
            if(creating) {mode="idle";online=true;videoFrames=true;}
            pendingMessages=workspace.pendingMessages.computeIfAbsent(id,key->new LinkedHashMap<>());
            files=selections.computeIfAbsent(id,key->new ArrayList<>());
            LinearLayout top=fill(body,box(true)); padding(top,6,8);
            top.addView(icon("back","Recent chats",TEXT,MainActivity.this::back));
            LinearLayout info=flex(top,box(false));
            heading=fill(info,single(creating?"New chat":summary.optString("title"),17,TEXT,true)); gap(info,4);
            subtitle=fill(info,single("Loading latest turn…",12,MUTED,false));
            reconnectButton.setVisibility(View.GONE);
            top.addView(reconnectButton,WRAP,WRAP);
            if(!creating) top.addView(icon("menu","Chat options",TEXT,()->sessionMenu(id,heading.getText().toString())));
            line(body);
            fill(body,note); notice("");
            if(creating) flex(body,new Space(MainActivity.this));
            else buildTimeline();
            buildComposer();
        }

        void buildTimeline() {
            FrameLayout viewport=pullArea(list,more,
                ()->!next.isEmpty() && more.isEnabled() && !sending && !pendingPage,more::performClick);
            FrameLayout.LayoutParams params=new FrameLayout.LayoutParams(dp(46),dp(46),Gravity.BOTTOM|Gravity.CENTER_HORIZONTAL);
            params.bottomMargin=dp(10);
            clickable(jump,WHITE,23,this::jumpToLatest);
            jump.setElevation(dp(5));
            jump.setVisibility(View.INVISIBLE);
            viewport.addView(jump,params);
            list.addOnLayoutChangeListener((v,l,t,r,b,ol,ot,or,ob)->{
                if(b-t!=ob-ot && editor!=null) editor.post(this::revealEditFiles);
            });
            list.setOnScrollListener(new AbsListView.OnScrollListener() {
                public void onScrollStateChanged(AbsListView view,int state) {
                    if (state==SCROLL_STATE_TOUCH_SCROLL) scrollVersion++;
                    scrolling=state!=SCROLL_STATE_IDLE;
                    if (scrolling) following=false;
                    else { following=atBottom(); list.invalidate(); }
                }
                public void onScroll(AbsListView view,int first,int count,int total) {
                    if (scrolling) following=atBottom();
                }
            });
            viewport.addOnAttachStateChangeListener(new View.OnAttachStateChangeListener() {
                final ViewTreeObserver.OnPreDrawListener align=Chat.this::alignLatest;
                public void onViewAttachedToWindow(View v) {
                    v.getViewTreeObserver().addOnPreDrawListener(align);
                }
                public void onViewDetachedFromWindow(View v) {
                    v.getViewTreeObserver().removeOnPreDrawListener(align);
                }
            });
            LinearLayout header=box(false);
            fill(header,more); more.setVisibility(View.GONE);
            list.addHeaderView(header,null,false);
            progress.setVisibility(View.GONE);
            padding(progress,8,12);
            LinearLayout footer=box(false);
            fill(footer,progress);
            fill(footer,liveChanges);
            list.addFooterView(footer,null,false);
            list.setAdapter(rows);
        }

        void buildComposer() {
            LinearLayout bottom=fill(body,box(false));
            padding(bottom,12,10);
            hint=fill(bottom,label("",13,RED,false));
            padding(hint,8,8); hint.setVisibility(View.GONE);
            fill(bottom,followUps);
            fill(bottom,access.card);
            fill(bottom,questions.card);
            fill(bottom,composer);
            composer.setBackground(shape(WHITE,24,LINE));padding(composer,6,5);
            HorizontalScrollView tray=fill(composer,new HorizontalScrollView(MainActivity.this));
            tray.setHorizontalScrollBarEnabled(false);
            padding(tray,6,0);
            tray.addView(fileBar,WRAP,WRAP);
            showFiles();
            draft.setText(drafts.getOrDefault(id,""));
            draft.setSelection(draft.length());
            draft.addOnLayoutChangeListener((v,l,t,r,b,ol,ot,or,ob)->alignDraftCaret());
            draft.addTextChangedListener(new TextWatcher(){
                boolean acceptSpace;
                public void beforeTextChanged(CharSequence s,int start,int count,int after){
                    acceptSpace=s.length()==0 && after==1 && draft.hasFocus() && canSuggest()
                            && suggestion.contentEquals(draft.getHint());
                }
                public void onTextChanged(CharSequence s,int start,int before,int count){}
                public void afterTextChanged(Editable s){
                    if (acceptSpace && s.length()==1 && s.charAt(0)==' '
                            && android.view.inputmethod.BaseInputConnection.getComposingSpanStart(s)<0) {
                        // Let the input connection finish updating selection before replacing the space.
                        String expected=suggestion, expectedHead=head;
                        draft.post(()->{
                            Editable text=draft.getText();
                            if (current!=Chat.this || !resumed || !draft.hasFocus() || !canSuggest()
                                    || !head.equals(expectedHead) || !suggestion.equals(expected)
                                    || !" ".contentEquals(text)
                                    || android.view.inputmethod.BaseInputConnection.getComposingSpanStart(text)>=0) return;
                            text.replace(0,1,expected);
                            draft.setSelection(text.length());
                        });
                    }
                    if (s.length()>0) alignDraftCaret();
                    if (current!=Chat.this) return;
                    if (s.length()==0) drafts.remove(id); else drafts.put(id,s.toString());
                    buttons();
                }
            });
            fill(composer,input);
            add(input,attach,dp(42),dp(46),0);
            flex(input,draft);
            add(input,mic,dp(40),dp(46),0);
            fill(composer,settingsRow);
            settingsRow.setGravity(Gravity.CENTER_VERTICAL);
            add(settingsRow,access.shield,dp(42),dp(46),0);
            placeModelButton(settingsRow);
            updateModelButton();
            actions.setGravity(Gravity.CENTER_VERTICAL|Gravity.END);
            actions.addView(workingActions,WRAP,WRAP);
            queue=compactButton(workingActions,"Queue",FAINT,TEXT,() -> submit("queue",turn));
            steer=compactButton(workingActions,"Steer",GREEN,WHITE,() -> submit("steer",turn));
            send=add(actions,icon("send","Send message",WHITE,null),dp(46),dp(46),0);
            clickable(send,GREEN,24,() -> submit("send",""));
            compactAction(send);
            turnButton=add(actions,icon("turn","Stop turn",RED,null),dp(46),dp(46),0);
            compactAction(turnButton);
            bindTurnButton(false);
            buttons();
        }

        boolean atBottom() {
            int count=list.getChildCount();
            return count>0 && list.getLastVisiblePosition()==list.getCount()-1 &&
                list.getChildAt(count-1).getBottom()<=list.getHeight()-list.getPaddingBottom()+1;
        }

        void jumpToLatest() {
            list.smoothScrollBy(0,0);
            scrolling=false;
            following=true;
            list.setSelection(list.getCount()-1);
            jump.setVisibility(View.INVISIBLE);
        }

        // Selecting the final row alone leaves a tall reply at its first line.
        // Align its measured lower edge after text, keyboard and queue layout.
        boolean alignLatest() {
            if (current!=this || rows.getCount()==0 || list.getChildCount()==0 || list.getHeight()<=0) return true;
            boolean end=atBottom();
            // Collapsing activity or closing an editor can reach the bottom
            // without a scroll-state callback. Re-arm before the next update.
            if (end && !scrolling && editor==null && !selectingMessage()) following=true;
            // Allow one pass to locate the row and one to align it. Never
            // suppress drawing indefinitely if ListView clamps the offset.
            if (following && !scrolling && editor==null && !selectingMessage() && !end && alignmentPasses<2) {
                alignmentPasses++;
                int last=list.getCount()-1;
                int offset=0;
                if (list.getLastVisiblePosition()==last) {
                    offset=list.getHeight()-list.getPaddingTop()-list.getPaddingBottom()
                        -list.getChildAt(list.getChildCount()-1).getHeight();
                }
                list.setSelectionFromTop(last,offset);
                return false;
            }
            alignmentPasses=0;
            jump.setVisibility(editor!=null || end?View.INVISIBLE:View.VISIBLE);
            return true;
        }

        void bindTurnButton(boolean resume) {
            turnButton.setActivated(resume);
            turnButton.setContentDescription(resume?"Resume":"Stop turn");
            clickable(turnButton,resume?PALE:0xffffefec,24,()->{
                if (turnButton.isActivated()) submit("resume",resumable);
                else if (!turn.isEmpty()) submit("stop",turn);
            });
        }

        void alignDraftCaret() {
            // The hint can grow the wrap-content field while the empty editable stays one line.
            android.text.Layout text=draft.getLayout();
            boolean wrapped=draft.length()==0 && text!=null && draft.getHeight()>Math.max(
                    draft.getMinHeight(),text.getHeight()+draft.getCompoundPaddingTop()+draft.getCompoundPaddingBottom());
            int gravity=(draft.getGravity() & ~Gravity.VERTICAL_GRAVITY_MASK)
                    | (wrapped?Gravity.TOP:Gravity.CENTER_VERTICAL);
            if (draft.getGravity()!=gravity) draft.setGravity(gravity);
        }

        void buttons() {
            boolean running=!turn.isEmpty();
            boolean resume=isIdle() && !resumable.isEmpty();
            boolean separate=running || resume;
            LinearLayout parent=separate?composer:input;
            if (actions.getParent()!=parent) {
                if (actions.getParent()!=null) ((ViewGroup)actions.getParent()).removeView(actions);
                add(parent,actions,separate?FULL:WRAP,WRAP,0);
            }
            workingActions.setVisibility(running?View.VISIBLE:View.GONE);
            turnButton.setVisibility(separate?View.VISIBLE:View.GONE);
            if (turnButton.isActivated()!=resume) bindTurnButton(resume);
            jump.setActivated(running || mode.equals("active"));
            enabled(draft,editor==null && (!(this instanceof NewChat) || !sending));
            enabled(mic,canDictate());
            enabled(access.shield,online && editor==null && !sending && !reading);
            enabled(attach,directInput && editor==null && !sending && !reading && files.size()<4);
            boolean ready=directInput && editor==null && online && !sending && !reading && (!files.isEmpty() || !draft.getText().toString().trim().isEmpty());
            send.setVisibility(running?View.GONE:View.VISIBLE);
            enabled(send,ready && isIdle());
            enabled(turnButton,editor==null && online && !sending && ((resume && directInput) || running && !turn.equals(stopping)));
            enabled(steer,ready && running);
            enabled(queue,ready && running);
            String prompt=running?"Steer or queue a follow-up":"Message Codex";
            boolean showSuggestion=canSuggest() && draft.length()==0;
            if (showSuggestion) prompt=suggestion;
            composerHint(draft,prompt);
            int hintColor=showSuggestion?0xff949e9b:MUTED;
            if (draft.getCurrentHintTextColor()!=hintColor) draft.setHintTextColor(hintColor);
        }

        void messageBar(LinearLayout wrap,JSONObject msg,boolean user) {
            LinearLayout bar=fill(wrap,box(true));
            if (!user) wrap.setTag(new ReplyFooter(msg.optString("sourceTurn"),bar));
            bar.setGravity(Gravity.CENTER_VERTICAL | (user?Gravity.END:Gravity.START));
            if (msg.has("pendingMessage")) {
                boolean active=msg.optString("sourceTurn").isEmpty() || turn.equals(msg.optString("sourceTurn"));
                bar.setMinimumHeight(dp(42));
                add(bar,single(active?"Pending":"Unconfirmed",12,MUTED,false),WRAP,WRAP,0);
                if (!active) add(bar,icon("clear","Dismiss unconfirmed message",MUTED,()->{
                    pendingMessages.remove(msg.optString("pendingMessage"));
                    refreshPendingMessages();
                }),dp(42),dp(42),0);
                if (msg.optString("text").isEmpty()) return;
            }
            long time=msg.optLong("timeMs");
            if (time>0) {
                java.time.ZonedDateTime when=java.time.Instant.ofEpochMilli(time).atZone(java.time.ZoneId.systemDefault());
                String stamp=when.format(java.time.format.DateTimeFormatter.ofPattern(
                    when.toLocalDate().equals(java.time.LocalDate.now())?"HH:mm":"MMM d, HH:mm",Locale.ENGLISH));
                TextView label=single((user?"Sent ":"Completed ")+stamp,12,MUTED,false);
                label.setTooltipText(when.toString());
                add(bar,label,WRAP,WRAP,0);
                gap(bar,4);
            }
            if (user && msg.has("attachments") && msg.optString("text").isEmpty()) return;
            boolean live=msg.optBoolean("streaming");
            if (live && msg.optBoolean("clipped")) return;
            boolean edit=user && editor==null && canEdit() && msg.optBoolean("editable");
            boolean branch=!user && !live && msg.optBoolean("finalReply") && !msg.optString("sourceTurn").isEmpty();
            int width=dp(edit || branch ? 36 : 42);
            if (edit || branch) gap(bar,3);
            add(bar,icon("copy",live?"Copy so far":"Copy message",MUTED,()->messageAction(msg,false)),width,dp(42),0);
            if (branch) {
                add(bar,icon("branch","Branch in new chat",MUTED,()->{
                    Pc host=pc;
                    new AlertDialog.Builder(MainActivity.this).setTitle("Branch in new chat?")
                        .setMessage("Copy the conversation through this reply. Later messages stay in this chat.")
                        .setNegativeButton("Cancel",null).setPositiveButton("Branch",(d,w)->{
                            if (host==pc && current==this) sessionAction("branch",id,msg.optString("sourceTurn"),"","");
                        }).show();
                }),width,dp(42),0);
            }
            if (edit) {
                add(bar,icon("edit","Edit message",MUTED,()->messageAction(msg,true)),width,dp(42),0);
                gap(bar,3);
            }
        }

        boolean canEdit() {
            return online && !sending && directInput && desktopAllowsEdit && isIdle() && !head.isEmpty();
        }

        void messageAction(JSONObject msg,boolean edit) {
            if (!edit && !msg.has("sourceTurn") && msg.optString("text").endsWith("…")) {
                toast("Update the companion to copy the full message."); return;
            }
            if (!edit && !msg.optBoolean("clipped")) {
                copyMessage(msg.optString("text"));
                return;
            }
            if (edit && !canEdit()) {
                toast(submittingEdit?"Applying edit…":sending?"Sending…":
                    !online || head.isEmpty()?"Waiting for the latest chat…":
                    isIdle()?"Editing is unavailable for this chat.":"Wait for this turn to finish.");
                return;
            }
            String atOpen=head;
            if (edit && !msg.optBoolean("clipped")) {
                editMessage(msg,msg.optString("text"),atOpen);
                return;
            }
            if (edit) toast("Loading full message…");
            Pc host=pc;
            network.execute(()->{
                try {
                    JSONObject full=host.post("/message",new JSONObject().put("id",id).put("action",edit?"edit":"copy")
                        .put("turnId",msg.getString("sourceTurn")).put("itemId",msg.getString("id")));
                    String source=full.getString("text");
                    main.post(()->{
                        if (current!=this || !foreground) return;
                        if (!edit) copyMessage(source);
                        else if (atOpen.equals(head) && canEdit()) editMessage(full,source,atOpen);
                        else toast("The conversation changed. Try again.");
                    });
                } catch(Exception ex) { main.post(()->{if (current==this) toast(error(ex));}); }
            });
        }

        LinearLayout editor;
        String editId;
        EditText editField;
        EditFiles editFiles;

        boolean editing(JSONObject msg) {
            return editor!=null && editId.equals(msg.optString("id"));
        }

        void updateComposerVisibility() {
            composer.setVisibility(editor==null?View.VISIBLE:View.GONE);
            ((View)fileBar.getParent()).setVisibility(editor==null && !files.isEmpty()?View.VISIBLE:View.GONE);
        }

        void closeEditor() {
            hideKeyboard();
            editField.clearFocus();
            editField=null;
            editFiles=null;
            editor=null;
            placeModelButton(settingsRow);
            editId=null;
            updateComposerVisibility();
            list.setItemsCanFocus(false);
            rows.notifyDataSetChanged();
            buttons();
        }

        // ListView may keep only the caret visible after a keyboard resize.
        void revealEditFiles() {
            if(current!=this || editor==null || editor.getParent()!=list || scrolling) return;
            int top=list.getPaddingTop(), bottom=list.getHeight()-list.getPaddingBottom();
            // Reserve the measured attachment, warning and action rows before sizing text.
            int available=bottom-top-(editor.getHeight()-editField.getHeight());
            int lines=Math.max(1,Math.min(6,(available-editField.getCompoundPaddingTop()
                -editField.getCompoundPaddingBottom())/Math.max(1,editField.getLineHeight())));
            if(editField.getMaxLines()!=lines) {
                editField.setMaxLines(lines);
                editField.post(this::revealEditFiles);
                return;
            }
            if(editor.getHeight()>bottom-top) return;
            if(editor.getTop()<top) list.scrollListBy(editor.getTop()-top);
            else if(editor.getBottom()>bottom) list.scrollListBy(editor.getBottom()-bottom);
        }

        void editMessage(JSONObject msg,String source,String atOpen) {
            if (editor!=null || sending || current!=this) return;
            String key=msg.optString("id");
            int index=0;
            while (index<rows.getCount() && !key.equals(rows.getItem(index).optString("id"))) index++;
            if (index==rows.getCount()) { toast("This message is no longer available."); return; }

            releaseMessage();
            following=false;
            editId=key;
            editor=box(false);
            updateComposerVisibility();
            editor.addOnLayoutChangeListener((v,l,t,r,b,ol,ot,or,ob)->{
                if(v==editor && (b-t!=ob-ot || t<0 && ot>=0)) v.post(this::revealEditFiles);
            });
            padding(editor,6,10);
            LinearLayout card=fill(editor,box(false));
            card.setBackground(shape(PALE,21,0));
            padding(card,10,10);
            JSONArray kept=msg.optJSONArray("attachments");
            if (!msg.optString("fileRevision").isEmpty()) {
                editFiles=new EditFiles(this,msg,card,true,null);
                editFiles.render();
            } else if (kept!=null && kept.length()>0) {
                new EditFiles(this,msg,card,false,null).render();
                TextView note=fill(card,label(kept.length()==1?"Keeping 1 attachment":"Keeping "+kept.length()+" attachments",12,MUTED,true));
                padding(note,6,6);
            }
            EditText value=fill(card,field("Message",true));
            editField=value;
            value.setMaxLines(6);
            value.setOnTouchListener((v,event)->{
                if (v.canScrollVertically(-1) || v.canScrollVertically(1))
                    v.getParent().requestDisallowInterceptTouchEvent(true);
                return false;
            });
            padding(value,6,6);
            value.setText(source);
            value.setSelection(value.length());
            if (!atOpen.equals(TurnActivity.visibleTurn(msg,activityOwners))) {
                TextView warning=fill(card,label("Sending replaces this turn and removes later messages. File changes remain.",12,MUTED,false));
                padding(warning,6,6);
            }
            LinearLayout footer=fill(card,box(true));
            placeModelButton(footer);
            LinearLayout controls=add(footer,box(true),WRAP,WRAP,0);
            compactButton(controls,"Cancel",WHITE,TEXT,this::closeEditor);
            TextView confirm=compactButton(controls,"Send",TEXT,WHITE,()->{
                String revised=value.getText().toString();
                if (revised.trim().isEmpty()) return;
                if (revised.getBytes(java.nio.charset.StandardCharsets.UTF_8).length>65536) {
                    value.setError("Limit the message to 64 KB."); return;
                }
                if (!canEdit() || !head.equals(atOpen)) {
                    toast("Chat unavailable or changed. Reopen the message."); return;
                }
                if(reading) return;
                EditFiles changes=editFiles;
                confirmUpload(changes==null?Collections.emptyList():changes.added,()->{
                    if(editField!=value || !canEdit() || !head.equals(atOpen)) return;
                    if(applyingModel) {toast("Saving model settings…");return;}
                    closeEditor();
                    postAction("edit",msg.optString("sourceTurn"),revised,key,source,atOpen,changes);
                });
            });
            enabled(confirm,!source.trim().isEmpty());
            value.addTextChangedListener(new TextWatcher() {
                public void beforeTextChanged(CharSequence s,int start,int count,int after) {}
                public void onTextChanged(CharSequence s,int start,int before,int count) {}
                public void afterTextChanged(Editable s) { enabled(confirm,!s.toString().trim().isEmpty()); }
            });
            buttons();
            list.setItemsCanFocus(true);
            // setItemsCanFocus(false) blocks descendants, but true does not undo it.
            list.setDescendantFocusability(ViewGroup.FOCUS_AFTER_DESCENDANTS);
            rows.notifyDataSetChanged();
            list.setSelectionFromTop(index+list.getHeaderViewsCount(),0);
            value.post(()->{
                if (current!=this || editField!=value || !editing(msg) || !value.isAttachedToWindow()) return;
                if (!value.requestFocus()) return;
                getSystemService(android.view.inputmethod.InputMethodManager.class)
                    .showSoftInput(value,android.view.inputmethod.InputMethodManager.SHOW_IMPLICIT);
            });
        }

        void submit(String action,String expected) {
            if (editor!=null || !online || sending || current!=this || (!directInput && !action.equals("stop"))) return;
            if (action.equals("resume")) {
                if (expected.isEmpty() || !expected.equals(resumable) || !turn.isEmpty()) return;
            } else if (!expected.equals(turn)) return;
            String text=action.equals("stop") || action.equals("resume")?"":draft.getText().toString();
            if(action.equals("send") || action.equals("queue") || action.equals("steer")) {
                confirmUpload(files,()->{
                    if(!sending && expected.equals(turn)) postAction(action,expected,text,"","","",null);
                    else toast("Turn changed. Check your draft.");
                });
            } else postAction(action,expected,text,"","","",null);
        }

        void postAction(String action,String expected,String text,String item,String source,String atOpen,EditFiles changes) {
            if(applyingModel && !action.equals("stop")) {toast("Saving model settings…");return;}
            long deadline=System.nanoTime()+LiveSocket.EDIT_TIMEOUT;
            String settingsProvider=provider;
            ModelPicker.Choice settings=switch(action) {
                case "send","resume","edit" -> turnSettings.get(id);
                default -> null;
            };
            String requestId=UUID.randomUUID().toString();
            List<Attachment> selected=action.equals("send") || action.equals("steer") || action.equals("queue") ?
                new ArrayList<>(files):changes==null?Collections.emptyList():new ArrayList<>(changes.added);
            boolean steering=action.equals("steer");
            boolean ordinary=action.equals("send");
            // The live feed may advance before the HTTP acknowledgement.
            String sentFrom=head;
            boolean keepLive=ordinary || steering;
            if (!keepLive) { unsubscribe(); actionVersion++; }
            // A scroll after the tap takes precedence over following the send.
            int scrollAtSend=scrollVersion;
            sending=true; buttons();
            submittingEdit=action.equals("edit");
            if (submittingEdit) {
                reloadHistory=true;
                subtitle.setText("Applying edit…");
                subtitle.setTextColor(MUTED);
            }
            rows.notifyDataSetChanged();
            if (!keepLive) main.removeCallbacks(tick);
            Pc host=pc;
            Runnable submit=() -> {
                boolean attempted=false;
                try {
                    JSONObject payload=new JSONObject().put("id",id).put("action",action)
                        .put("turnId",expected).put("requestId",requestId).put("text",text);
                    if (action.equals("edit")) payload.put("itemId",item).put("originalHash",Pc.originalHash(source)).put("headId",atOpen);
                    if (settings!=null) payload.put("settings",settings.payload()).put("settingsProvider",settingsProvider);
                    if (!selected.isEmpty()) payload.put("files",Attachment.encode(getContentResolver(),selected,videoFrames,photoPreviews,host,documentPreviews));
                    if(changes!=null && changes.changed())
                        payload.put("revision",changes.revision).put("removeAttachments",new JSONArray(changes.removed));
                    attempted=true;
                    JSONObject result;
                    if (action.equals("edit")) { result=null; LiveSocket.submitEdit(host,payload,Attachment.total(selected)>(8<<20)?
                        System.nanoTime()+LiveSocket.EDIT_TIMEOUT:deadline);
                    } else result=host.post("/action",payload);
                    main.post(() -> {
                        if (current==null || pc!=host) return;
                        if (ordinary && !sentFrom.isEmpty()) workspace.sentFromHead.put(id,sentFrom);
                        if (!action.equals("edit") && !text.isEmpty() && draft.getText().toString().equals(text)) draft.setText("");
                        if (!action.equals("edit") && !selected.isEmpty()) {files.removeAll(selected);showFiles();}
                        if (keepLive) {
                            messageAccepted(steering?result.optString("steerId"):requestId,steering?expected:"",text,selected);
                            if (ordinary && current==this && scrollVersion==scrollAtSend && !selectingMessage())
                                jumpToLatest();
                            return;
                        }
                        if (action.equals("stop")) stopping=expected;
                        if (action.equals("resume") || action.equals("edit")) following=true;
                        submitted();
                    });
                } catch(Exception e) {
                    boolean rejected=!attempted || e instanceof Pc.EditRejected;
                    main.post(() -> {
                        if (current!=this) return;
                        if (ordinary && e instanceof Pc.SendUnconfirmed && !sentFrom.isEmpty())
                            workspace.sentFromHead.put(id,sentFrom);
                        AlertDialog.Builder failure=new AlertDialog.Builder(MainActivity.this).setTitle("Check this chat");
                        if (action.equals("edit")) {
                            failure.setTitle(rejected ? "Edit failed" : "Edit not confirmed");
                            failure.setNeutralButton("Copy edit",(d,w)->copyMessage(text));
                            if(rejected && changes!=null && changes.changed())
                                failure.setNegativeButton("Restore draft",(d,w)->{
                                    if(current!=this || pc!=host || editor!=null || !head.equals(atOpen) || sending) {
                                        toast("Chat changed. Reopen the message.");return;
                                    }
                                    for(JSONObject m:history) if(item.equals(m.optString("id")) &&
                                            changes.revision.equals(m.optString("fileRevision"))) {
                                        editMessage(m,source,atOpen);
                                        if(editFiles!=null) {
                                            editField.setText(text);
                                            editField.setSelection(text.length());
                                            editFiles.removed.addAll(changes.removed);
                                            editFiles.added.addAll(selected);
                                            editFiles.render();
                                        }
                                        return;
                                    }
                                    toast("Chat changed. Reopen the message.");
                                });
                        }
                        failure.setMessage(error(e)+"\n\nCheck the latest messages before retrying.")
                            .setPositiveButton("OK",null).show();
                        submitted();
                    });
                }
            };
            // History downloads can occupy every worker in the shared pool.
            if (submittingEdit || keepLive) new Thread(submit,"CoDirex-"+action).start();
            else network.execute(submit);
        }

        void submitted() {
            if (submittingEdit) subtitle.setText("Refreshing…");
            submittingEdit=false;
            sending=false; online=false; buttons();
            if (current==this) later(150);
        }

        @Override boolean independentHistory() { return sliced; }
        final TurnPager pager=new TurnPager();
        boolean sliced, fetchingHistory;
        int historyGeneration;

        JSONObject readPage(Pc host,String anchor) throws Exception {
            JSONObject query=new JSONObject().put("id",id);
            if (!anchor.isEmpty()) query.put("cursor",anchor);
            JSONObject reply=host.chat(query);
            if (!id.equals(reply.getString("id"))) throw new Pc.Failure("Different chat returned.");
            preparePage(reply);
            return reply;
        }

        void preparePage(JSONObject reply) {
            JSONArray page=reply.optJSONArray("messages");
            if (page!=null) for (int i=0;i<page.length();i++) {
                JSONObject msg=page.optJSONObject(i);
                if (msg!=null && msg.optString("role").equals("assistant")) markdown.prepare(msg.optString("text"));
            }
        }

        void historyStep() {
            if (!sliced || current!=this || fetchingHistory) return;
            boolean busy=pager.remaining>0 && !pager.failed;
            more.setEnabled(!busy);
            more.setText(pager.failed?"Retry loading earlier messages":busy?"Loading earlier messages…":"Load earlier messages");
            if (!busy) { pull.finish(); return; }
            if (!foreground || sending || reloadHistory) return;
            if (selectingMessage()) { later(350); return; }
            fetchingHistory=true;
            String cursor=pager.cursor;
            int generation=historyGeneration, version=actionVersion;
            Pc host=pc;
            network.execute(()->{
                try {
                    JSONObject page=readPage(host,cursor);
                    main.post(()->historyResult(generation,version,page));
                } catch (Exception ex) {
                    main.post(()->historyResult(generation,version,null));
                }
            });
        }

        void historyResult(int generation,int version,JSONObject reply) {
            if (current!=this || generation!=historyGeneration) return;
            fetchingHistory=false;
            if (version!=actionVersion || sending || reloadHistory) return;
            if (selectingMessage()) { later(350); return; }
            if (reply==null || !reply.optBoolean("slice") || !pager.append(reply)) {
                pager.failed=true;
            } else {
                merge(reply,true,false);
            }
            historyStep();
        }

        @Override void load(boolean older) {
            if (older && sliced) {
                pendingPage=false;
                if (!sending && !next.isEmpty() && more.isEnabled()) {
                    pager.pull();
                    historyStep();
                } else if (!fetchingHistory) pull.finish();
                return;
            }
            if (loading || sending) {
                if (older) {pendingPage=false;pull.finish();}
                return;
            }
            String anchor=older?next:"";
            int version=actionVersion;
            if (older && anchor.isEmpty()) {pendingPage=false;pull.finish();return;}
            Pc host=pc;
            fetchPage(older,() -> readPage(host,anchor),reply -> {
                if (older || (pendingPage && !foreground)) {pendingPage=false;pull.finish();}
                if (version!=actionVersion) { later(150); return; }
                // Keep the current text layout stable while the user adjusts a selection.
                if (!older && selectingMessage()) { unsubscribe(); later(650); return; }
                boolean wasEditable=canEdit();
                ChatState.Activity previousActivity=activity;
                if (!older) {
                    online=true;
                    reconnectButton.setVisibility(View.GONE);
                    mode=ChatState.mode(reply);
                    directInput=reply.optBoolean("canAcceptDirectInput",true);
                    turn=reply.optString("turnId");
                    String key=turn+":"+reply.optString("changes");
                    if (!changeKey.equals(key)) {
                        changeKey=key;
                        liveChanges.removeAllViews();
                        TurnDiff.addPill(MainActivity.this,liveChanges,reply.optJSONObject("changes"),host,id,turn,network,6);
                    }
                    updateProgress(reply);
                    if (!turn.equals(stopping)) stopping="";
                    if (retryRead || !head.equals(reply.optString("headId"))) {
                        attempted="";
                        retryRead=false;
                    }
                    desktopAllowsEdit=reply.optBoolean("canEdit",true);
                    if (editor!=null && (!canEdit() || !head.equals(reply.optString("headId")))) {
                        String unsent=editField.getText().toString();
                        closeEditor();
                        new AlertDialog.Builder(MainActivity.this).setTitle("Chat changed on the computer")
                            .setMessage("Your edit was not sent. Copy it before reopening the message.")
                            .setNeutralButton("Copy edit",(d,w)->copyMessage(unsent))
                            .setPositiveButton("Dismiss",null).show();
                    }
                    suggestion=ChatState.suggestion(head,suggestion,reply);
                    head=reply.optString("headId");
                    if (reply.has("desktopSettings")) {
                        ModelPicker.Choice nextChoice=ModelPicker.desktop(reply.optJSONObject("desktopSettings"));
                        String nextProvider=reply.optString("modelProvider");
                        if (!Objects.equals(desktopChoice,nextChoice) || !provider.equals(nextProvider)) {
                            setProvider(nextProvider);
                            if (nextChoice!=null && reply.has("modelProvider") && modelButton.isEnabled()
                                && (modelOptions==null || desktopChoice==null || !desktopChoice.model().equals(nextChoice.model()))) loadModelLabel();
                            desktopChoice=nextChoice;
                            updateModelButton();
                        }
                    }
                    receipt=reply.optString("revision");
                    supportsFiles=reply.optBoolean("uploads");
                    videoFrames=reply.optBoolean("videoFrames");
                    documentPreviews=reply.optBoolean("documentPreviews");
                    photoPreviews=reply.optBoolean("photoPreviews");
                    resumable=reply.optString("resumeId");
                    heading.setText(reply.optString("title"));
                    boolean unavailable=reply.optBoolean("queueUnavailable");
                    if (!unavailable) followUps.update(id,reply.optJSONArray("queue"));
                    String warning=unavailable?"  ·  Queue unavailable":"";
                    String project=projectName(reply);
                    subtitle.setText(ChatState.status(mode)+warning+(project.isEmpty()?"":"  ·  "+project));
                    subtitle.setTextColor(turn.isEmpty()?MUTED:GREEN);
                    access.reflectMode(reply.optString("permissionMode"));
                    boolean hasApproval=access.update(reply.optJSONArray("approvals"),turn);
                    boolean hasQuestion=questions.update(reply.optJSONArray("questions"),turn);
                    String prompt=switch(mode) {
                        case "waitingOnApproval" -> hasApproval?"":"Review the approval request on your computer.";
                        case "bothPending" -> hasApproval?(hasQuestion?"":"Answer the pending question on your computer."):hasQuestion?"Review the approval request on your computer.":"Review the approval request and answer the question on your computer.";
                        case "waitingOnUserInput" -> hasQuestion?"":"Answer the pending question on your computer.";
                        default -> directInput?"":"This chat does not accept direct input.";
                    };
                    hint.setText(prompt); hint.setVisibility(prompt.isEmpty()?View.GONE:View.VISIBLE);
                    buttons(); notice("");
                }
                if (!older) {
                    boolean progressive=reply.optBoolean("slice");
                    if (progressive && pager.latest(reply,reloadHistory || !sliced)) {
                        historyGeneration++;
                        fetchingHistory=false;
                        pull.finish();
                    }
                    sliced=progressive;
                }
                merge(reply,older,wasEditable!=canEdit() || !activity.equals(previousActivity));
                if (!older) list.invalidate();
                historyStep();
                if (legacy) later(1200);
            },message -> {
                pendingPage=false; pull.finish();
                progress.setVisibility(View.GONE);
                if (!activity.equals(ChatState.Activity.NONE)) {
                    activity=ChatState.Activity.NONE;
                    rows.notifyDataSetChanged();
                }
                boolean hideEdits=canEdit();
                online=false;
                access.close();
                questions.connected(false);
                if (hideEdits) rows.notifyDataSetChanged();
                reconnectButton.setVisibility(View.VISIBLE);
                subtitle.setText("Disconnected"); subtitle.setTextColor(RED);
                buttons(); notice(message); later(3500);
            });
        }

        void merge(JSONObject reply, boolean older, boolean editChanged) {
            if (reply.has("completion") || reply.has("silentTurn")) Alerts.observe(MainActivity.this,Alerts.key(pc),reply);
            JSONArray page=reply.optJSONArray("messages");
            if (page == null) return;
            int from=list.getFirstVisiblePosition();
            int anchor=older && from==0 && list.getChildCount()>1?1:0;
            int top=list.getChildCount()==0?0:list.getChildAt(anchor).getTop()-list.getPaddingTop();
            if (older && (!sliced || pager.manual)) following=false;
            else if (!scrolling && editor==null && !selectingMessage() && atBottom()) following=true;
            LinkedHashMap<String,JSONObject> messages=new LinkedHashMap<>();
            boolean byTurn=reply.optBoolean("turnPaging");
            if (sliced) {
                pager.collect(messages);
                next=pager.cursor;
            } else {
                // Keep the oldest cursor through live updates, even for pages without visible items.
                boolean reset=!older && (!historyLoaded || reloadHistory || byTurn!=turnPaging);
                if (!older && !reset) for (JSONObject m:history) {
                    if (!m.optBoolean("streaming") && !m.optString("id").startsWith("status-"))
                        messages.put(m.optString("id"),m);
                }
                for (int i=0;i<page.length();i++) {
                    JSONObject m=page.optJSONObject(i);
                    if (m!=null) messages.put(m.optString("id"),m);
                }
                if (older) for (JSONObject m:history) messages.put(m.optString("id"),m);
                if (older || reset) next=cursor(reply);
            }
            historyLoaded=true;
            turnPaging=byTurn;
            if (!older) reloadHistory=false;
            more.setVisibility(next.isEmpty()?View.GONE:View.VISIBLE);
            Map<String,String> owners=sliced?pager.activityOwners():Collections.emptyMap();
            if (!owners.equals(activityOwners)) {
                activityOwners=owners;
                editChanged=true;
            }
            int before=rows.getCount();
            if (!editChanged && messages.size()==history.size()) {
                boolean same=true;
                int i=0;
                for (JSONObject m:messages.values()) {
                    JSONObject prior=history.get(i++);
                    if (!prior.optString("id").equals(m.optString("id")) ||
                        !prior.optString("clientId").equals(m.optString("clientId")) ||
                        prior.optLong("timeMs")!=m.optLong("timeMs") ||
                        !prior.optString("changes").equals(m.optString("changes")) ||
                        !prior.optString("heartbeatSummary").equals(m.optString("heartbeatSummary")) ||
                        prior.optBoolean("finalReply")!=m.optBoolean("finalReply") ||
                        prior.optBoolean("streaming")!=m.optBoolean("streaming") ||
                        !prior.optString("toolStatus").equals(m.optString("toolStatus")) ||
                        prior.optBoolean("toolFailed")!=m.optBoolean("toolFailed") ||
                        prior.optBoolean("browserComplete")!=m.optBoolean("browserComplete") ||
                        !prior.optString("activityGroup").equals(m.optString("activityGroup")) ||
                        !prior.optString("activityPast").equals(m.optString("activityPast")) ||
                        !prior.optString("activitySummary").equals(m.optString("activitySummary")) ||
                        prior.optBoolean("editable")!=m.optBoolean("editable") ||
                        !prior.optString("questionReplies").equals(m.optString("questionReplies")) ||
                        !prior.optString("fileRevision").equals(m.optString("fileRevision")) ||
                        !prior.optString("attachments").equals(m.optString("attachments")) ||
                        !prior.optString("photos").equals(m.optString("photos")) ||
                        !prior.optString("videos").equals(m.optString("videos")) ||
                        prior.optBoolean("clipped")!=m.optBoolean("clipped") ||
                        !prior.optString("sourceTurn").equals(m.optString("sourceTurn")) ||
                        !prior.optString("text").equals(m.optString("text"))) {same=false;break;}
                }
                if (same) return;
            }
            history.clear();history.addAll(messages.values());
            rebuildRows();
            int added=rows.getCount()-before;
            rows.notifyDataSetChanged();
            if (following && !scrolling) list.setSelection(list.getCount()-1);
            else if (older) list.setSelectionFromTop(Math.max(from,1)+added,top);
            else list.setSelectionFromTop(from,top);
        }
    }
}
