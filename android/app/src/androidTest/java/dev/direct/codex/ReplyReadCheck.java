package dev.direct.codex;

import android.app.*;
import android.content.Intent;
import android.view.View;
import android.widget.*;
import java.lang.reflect.*;
import java.util.*;
import java.util.concurrent.FutureTask;
import org.json.JSONObject;

// Disposable emulator only. Render the real chat with a local history and no desktop connection.
final class ReplyReadCheck {
    private static Field field(Object obj,String name) throws Exception {
        for (Class<?> cls=obj.getClass();cls!=null;cls=cls.getSuperclass()) {
            try {
                Field f=cls.getDeclaredField(name);
                f.setAccessible(true);
                return f;
            } catch (NoSuchFieldException ignored) {}
        }
        throw new NoSuchFieldException(name);
    }
    private static int footerBaseline(View row,int width,String prefix) {
        row.measure(View.MeasureSpec.makeMeasureSpec(width,View.MeasureSpec.EXACTLY),View.MeasureSpec.UNSPECIFIED);
        row.layout(0,0,width,row.getMeasuredHeight());
        LinearLayout wrap=(LinearLayout)row;
        LinearLayout bar=(LinearLayout)wrap.getChildAt(wrap.getChildCount()-1);
        TextView status=(TextView)bar.getChildAt(0);
        check(status.getText().toString().startsWith(prefix),"unexpected status");
        return bar.getTop()+status.getTop()+status.getBaseline()-wrap.getChildAt(wrap.getChildCount()-2).getBottom();
    }

    private static void check(boolean ok,String msg) {
        if (!ok) throw new AssertionError(msg);
    }
    @SuppressWarnings("unchecked")
    static void checkRequestRows(Instrumentation test) throws Exception {
        MainActivity ui=(MainActivity)test.startActivitySync(new Intent(test.getTargetContext(),MainActivity.class)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
        FutureTask<Void> render=new FutureTask<>(()->{
            field(ui,"pc").set(ui,new Pc("127.0.0.1:8731","fixture",new byte[]{1,2,3}));
            var ctor=Class.forName(MainActivity.class.getName()+"$Threads").getDeclaredConstructor(MainActivity.class);
            ctor.setAccessible(true);
            Object screen=ctor.newInstance(ui);
            BaseAdapter rows=(BaseAdapter)field(screen,"rows").get(screen);
            JSONObject item=new JSONObject().put("id","thread").put("title","Example").put("status","active");
            ((List<JSONObject>)field(rows,"data").get(rows)).add(item);
            for(String label:List.of("Needs input","Needs approval","Needs approval and input","Working")) {
                var flags=new org.json.JSONArray();
                if(label.contains("input")) flags.put("waitingOnUserInput");
                if(label.contains("approval")) flags.put("waitingOnApproval");
                item.put("activeFlags",flags);
                View row=rows.getView(0,null,new ListView(ui));
                ArrayList<View> hits=new ArrayList<>();
                row.findViewsWithText(hits,label,View.FIND_VIEWS_WITH_TEXT);
                check(hits.size()==1,"Missing list status "+label);
            }
            ui.finish();
            return null;
        });
        test.runOnMainSync(render);
        render.get();
    }

    private static void checkDot(Instrumentation test, MainActivity ui,String turn,boolean expected) throws Exception {
        FutureTask<Void> render=new FutureTask<>(()->{
            var ctor=Class.forName(MainActivity.class.getName()+"$Threads").getDeclaredConstructor(MainActivity.class);
            ctor.setAccessible(true);
            Object screen=ctor.newInstance(ui);
            BaseAdapter rows=(BaseAdapter)field(screen,"rows").get(screen);
            long now=System.currentTimeMillis()/1000;
            JSONObject item=new JSONObject().put("id","chat").put("title","Fixture");
            if (!turn.isEmpty()) item.put("completion",turn)
                .put("completedAt",now-(turn.equals("old")?86401:turn.equals("one")?3600:1800));
            else item.put("status","active");
            Alerts.observe(ui,Alerts.key((Pc)field(ui,"pc").get(ui)),item);
            ((List<JSONObject>)field(rows,"data").get(rows)).add(item);
            var row=rows.getView(0,null,new ListView(ui));
            ArrayList<android.view.View> hits=new ArrayList<>();
            row.findViewsWithText(hits,"Unread reply",android.view.View.FIND_VIEWS_WITH_CONTENT_DESCRIPTION);
            check(hits.size()==(expected?1:0),"phone unread dot for "+turn);
            return null;
        });
        test.runOnMainSync(render);
        render.get();
    }

    private static int queuePanels() {
        ArrayList<android.view.View> titles=new ArrayList<>();
        for(android.view.View root:android.view.inspector.WindowInspector.getGlobalWindowViews())
            root.findViewsWithText(titles,"Queued message",android.view.View.FIND_VIEWS_WITH_TEXT);
        return titles.size();
    }
    private static void queueDetails(Instrumentation test,MainActivity ui,Object chat) throws Exception {
        FutureTask<Void> open=new FutureTask<>(()->{
            Object queue=field(chat,"followUps").get(chat);
            Method dialog=queue.getClass().getDeclaredMethod("queueDialog",chat.getClass(),JSONObject.class,JSONObject.class,String.class);
            dialog.setAccessible(true);
            Object thumbs=field(ui,"thumbnails").get(ui);
            var cache=(android.util.LruCache<String,android.graphics.Bitmap>)field(thumbs,"decoded").get(thumbs);
            var names=new org.json.JSONArray();
            for(int i=0;i<3;i++) {
                names.put("photo "+i+".heic");
                cache.put("queue/chat/details/heic/"+i,swatch(0xff339977+i*0x330000));
            }
            names.put("setup.exe");
            JSONObject item=new JSONObject().put("id","heic").put("revision","details")
                .put("photos",new org.json.JSONArray("[0,1,2]")).put("attachments",names);
            JSONObject full=new JSONObject().put("attachments",names).put("text","2").put("draft","2").put("editFiles",true);
            dialog.invoke(queue,chat,item,full,"");
            return null;
        });
        test.runOnMainSync(open);
        open.get();
        for(boolean editing:List.of(false,true)) {
            settle(test);
            Thread.sleep(550);
            FutureTask<Void> verify=new FutureTask<>(()->{
                for(android.view.View root:android.view.inspector.WindowInspector.getGlobalWindowViews()) {
                    android.view.View button=root.findViewById(editing?android.R.id.button2:android.R.id.button1);
                    if(button==null || !button.isShown()) continue;
                    for(int i=0;i<3;i++) {
                        ArrayList<android.view.View> hits=new ArrayList<>();
                        root.findViewsWithText(hits,"photo "+i+".heic",android.view.View.FIND_VIEWS_WITH_CONTENT_DESCRIPTION);
                        FrameLayout tile=(FrameLayout)hits.get(0);
                        check(tile.isClickable() && tile.getChildAt(0) instanceof ImageView,"HEIC preview "+i);
                        FrameLayout slot=(FrameLayout)tile.getParent().getParent();
                        check(slot.getChildCount()==(editing?2:1),"removal controls");
                    }
                    ArrayList<android.view.View> docs=new ArrayList<>();
                    root.findViewsWithText(docs,"Preview setup.exe",android.view.View.FIND_VIEWS_WITH_CONTENT_DESCRIPTION);
                    check(docs.size()==1 && docs.get(0).isClickable(),"document preview card");
                    if(editing) button.performClick();
                    else {
                        ArrayList<android.view.View> actions=new ArrayList<>();
                        root.findViewsWithText(actions,"Edit",android.view.View.FIND_VIEWS_WITH_TEXT);
                        actions.get(0).performClick();
                    }
                    return null;
                }
                throw new AssertionError("queue panel missing");
            });
            test.runOnMainSync(verify);
            verify.get();
        }
        settle(test);
    }

    private static android.graphics.Bitmap swatch(int color) {
        android.graphics.Bitmap b=android.graphics.Bitmap.createBitmap(96,72,android.graphics.Bitmap.Config.ARGB_8888);
        b.eraseColor(color);
        return b;
    }

    @SuppressWarnings("unchecked")
    private static void editAttachments(Instrumentation test,MainActivity ui,Object chat,boolean queued) throws Exception {
        android.content.ContentValues values=new android.content.ContentValues();
        values.put("_display_name","local.png");
        values.put("mime_type","image/png");
        var resolver=ui.getContentResolver();
        var uri=resolver.insert(android.provider.MediaStore.Downloads.EXTERNAL_CONTENT_URI,values);
        var filter=new android.content.IntentFilter(Intent.ACTION_OPEN_DOCUMENT);
        filter.addDataType("*/*");
        filter.addCategory(Intent.CATEGORY_OPENABLE);
        var monitor=test.addMonitor(filter,new Instrumentation.ActivityResult(Activity.RESULT_OK,new Intent().setData(uri)),true);
        try {
            try(var out=resolver.openOutputStream(uri)) {
                swatch(0xff467cee).compress(android.graphics.Bitmap.CompressFormat.PNG,100,out);
            }
            var open=new FutureTask<Object>(()->{
                if(!queued) {
                    Object draft=field(chat,"editFiles").get(chat);
                    return draft;
                }
                Class<?> type=Class.forName(MainActivity.class.getName()+"$QueueDraft");
                Constructor<?> ctor=type.getDeclaredConstructor(MainActivity.class,chat.getClass(),JSONObject.class,JSONObject.class);
                ctor.setAccessible(true);
                Object thumbs=field(ui,"thumbnails").get(ui);
                var decoded=(android.util.LruCache<String,android.graphics.Bitmap>)field(thumbs,"decoded").get(thumbs);
                decoded.put("queue/chat/rev/msg/0",swatch(0xffdf5050));
                decoded.put("queue/chat/rev/msg/1",swatch(0xff23a582));
                decoded.put("queue/chat/rev/msg/video/2",swatch(0xffcd9f55));
                JSONObject item=new JSONObject().put("id","msg").put("revision","rev")
                    .put("photos",new org.json.JSONArray("[0,1]")).put("videos",new org.json.JSONArray("[2]"));
                Object draft=ctor.newInstance(ui,chat,item,new JSONObject().put("editFiles",true)
                    .put("draft","Caption").put("attachments",new org.json.JSONArray().put("same.jpg").put("same.jpg").put("clip.mp4")));
                LinearLayout rows=(LinearLayout)field(draft,"files").get(draft);
                FrameLayout first=(FrameLayout)rows.getChildAt(0);
                first.getChildAt(first.getChildCount()-1).performClick();
                check(field(draft,"removed").get(draft).equals(Set.of(0)),"wrong queued file removed");
                return draft;
            });
            test.runOnMainSync(open);
            Object draft=open.get();
            settle(test);
            android.view.View anchor=(android.view.View)field(draft,"attach").get(draft);
            test.runOnMainSync(anchor::performClick);
            settle(test);
            var choose=new FutureTask<Void>(()->{
                for(var root:android.view.inspector.WindowInspector.getGlobalWindowViews()) {
                    var hits=new java.util.ArrayList<android.view.View>();
                    root.findViewsWithText(hits,"Photos & videos",android.view.View.FIND_VIEWS_WITH_TEXT);
                    if(hits.isEmpty()) continue;
                    LinearLayout panel=(LinearLayout)hits.get(0).getParent().getParent();
                    var files=panel.getChildAt(1);
                    int[] button=new int[2],last=new int[2];
                    anchor.getLocationOnScreen(button);
                    files.getLocationOnScreen(last);
                    check(last[1]+files.getHeight()<=button[1],"attachment menu below add button "+queued);
                    files.performClick();
                    return null;
                }
                throw new AssertionError("no attachment popup "+queued);
            });
            test.runOnMainSync(choose);
            choose.get();
            for(int i=0;i<10;i++) {
                settle(test);
                if(!((List<?>)field(draft,"added").get(draft)).isEmpty()) break;
            }
            var verify=new FutureTask<Void>(()->{
                LinearLayout rows=(LinearLayout)field(draft,"files").get(draft);
                check(rows.getChildCount()==3,"kept files");
                if(!queued) {
                    android.view.View editor=(android.view.View)field(chat,"editor").get(chat);
                    android.view.View viewport=(android.view.View)editor.getParent();
                    check(editor.getTop()>=0 && editor.getBottom()<=viewport.getHeight(),
                        "attachment strip clipped: "+editor.getTop()+" / "+viewport.getHeight());
                }
                int[] colors={0xff23a582,0xffcd9f55,0xff467cee};
                for(int i=0;i<3;i++) {
                    FrameLayout slot=(FrameLayout)rows.getChildAt(i);
                    LinearLayout card=(LinearLayout)slot.getChildAt(0);
                    FrameLayout tile=(FrameLayout)card.getChildAt(0);
                    check(rows.getParent() instanceof android.widget.HorizontalScrollView
                        && rows.getOrientation()==LinearLayout.HORIZONTAL && slot.getTop()==0
                        && card.getHeight()==ui.dp(78) && rows.getHeight()==ui.dp(94)
                        && (i==0 || slot.getLeft()>=rows.getChildAt(i-1).getRight()),"horizontal strip "+i);
                    check((i==2?card:tile).isClickable(),"preview action");
                    ImageView image=(ImageView)tile.getChildAt(0);
                    check(((android.graphics.drawable.BitmapDrawable)image.getDrawable()).getBitmap().copy(android.graphics.Bitmap.Config.ARGB_8888,false).getPixel(0,0)==colors[i],"preview "+i);
                }
                check(((List<?>)field(draft,"added").get(draft)).size()==1,"picker result missing");
                FrameLayout added=(FrameLayout)rows.getChildAt(2);
                android.widget.HorizontalScrollView tray=(android.widget.HorizontalScrollView)rows.getParent();
                tray.scrollTo(rows.getWidth(),0);
                check(added.getRight()<=tray.getScrollX()+tray.getWidth(),"last attachment reachable");
                added.getChildAt(added.getChildCount()-1).performClick();
                check(rows.getChildCount()==2,"remove new file");
                if(queued) ((AlertDialog)field(draft,"dialog").get(draft)).cancel();
                check(((List<?>)field(chat,"files").get(chat)).isEmpty(),"changed main attachments");
                return null;
            });
            settle(test);
            Thread.sleep(900);
            test.runOnMainSync(verify);
            verify.get();
        } finally {
            test.removeMonitor(monitor);
            resolver.delete(uri,null,null);
        }
    }
    private static boolean hasBolt(TextView model) {
        if (!(model.getText() instanceof android.text.Spanned text)) return false;
        android.text.style.ImageSpan[] icons=text.getSpans(0,text.length(),android.text.style.ImageSpan.class);
        return icons.length==1 && text.getSpanStart(icons[0])==text.length()-4;
    }
    private static boolean posted(NotificationManager manager) {
        return Arrays.stream(manager.getActiveNotifications()).anyMatch(n->"chat".equals(n.getTag()) && n.getId()==2);
    }
    private static void tapCenter(Instrumentation test,android.view.View target) throws Exception {
        int[] xy=new int[2];
        target.getLocationOnScreen(xy);
        int x=xy[0]+target.getWidth()/2, y=xy[1]+target.getHeight()/2;
        long t=android.os.SystemClock.uptimeMillis();
        test.sendPointerSync(android.view.MotionEvent.obtain(t,t,0,x,y,0));
        test.sendPointerSync(android.view.MotionEvent.obtain(t,t+20,1,x,y,0));
        settle(test);
    }

    @SuppressWarnings("unchecked")
    private static void draftPhoto(Instrumentation test,MainActivity ui,Object chat,EditText draft,boolean visible) throws Exception {
        var resolver=ui.getContentResolver();
        var uri=UploadCheck.create(resolver,new ArrayList<>(),"draft.png","image/png");
        try {
            try(var out=resolver.openOutputStream(uri)) {
                swatch(0xff467cee).compress(android.graphics.Bitmap.CompressFormat.PNG,100,out);
            }
            Attachment photo=new Attachment(resolver,uri);
            var add=new FutureTask<LinearLayout>(()->{
                ((List<Attachment>)field(chat,"files").get(chat)).add(photo);
                Method show=chat.getClass().getDeclaredMethod("showFiles");
                show.setAccessible(true);
                show.invoke(chat);
                return (LinearLayout)field(chat,"fileBar").get(chat);
            });
            test.runOnMainSync(add);
            settle(test);
            var row=add.get();
            var slot=(FrameLayout)row.getChildAt(0);
            int ime=android.view.WindowInsets.Type.ime();
            tapCenter(test,slot.getChildAt(0));
            check(!draft.hasWindowFocus() && draft.getRootWindowInsets().isVisible(ime)==visible,"photo preview changed IME");
            test.sendKeyDownUpSync(android.view.KeyEvent.KEYCODE_BACK);
            settle(test);
            check(draft.hasWindowFocus() && draft.hasFocus() && draft.getRootWindowInsets().isVisible(ime)==visible,
                "photo dismissal changed draft focus or IME");
            tapCenter(test,slot.getChildAt(1));
            check(row.getChildCount()==0 && draft.hasFocus() && draft.getRootWindowInsets().isVisible(ime)==visible,
                "photo removal changed draft focus or IME");
        } finally {
            resolver.delete(uri,null,null);
        }
    }

    private static void settle(Instrumentation test) throws Exception {
        test.waitForIdleSync();
        Thread.sleep(400);
    }
    private static void followLatest(Instrumentation test,Ui ui,Object chat,ListView list) throws Exception {
        Method merge=chat.getClass().getDeclaredMethod("merge",JSONObject.class,boolean.class,boolean.class);
        Method end=chat.getClass().getDeclaredMethod("atBottom");
        merge.setAccessible(true);
        end.setAccessible(true);
        Field scrolling=field(chat,"scrolling"), loaded=field(chat,"historyLoaded");
        String tall=String.join("\n",Collections.nCopies(65,"streaming"));
        JSONObject tool=new JSONObject().put("id","tool").put("role","tool").put("text","check").put("sourceTurn","first");
        JSONObject reply=new JSONObject().put("id","final").put("role","assistant").put("finalReply",true)
            .put("text","Done").put("sourceTurn","first");
        JSONObject page=new JSONObject().put("messages",new org.json.JSONArray().put(tool).put(reply));
        FutureTask<Void> reset=new FutureTask<>(()->{
            scrolling.setBoolean(chat,false);
            loaded.setBoolean(chat,false);
            merge.invoke(chat,page,false,false);
            return null;
        });
        test.runOnMainSync(reset);
        reset.get();
        settle(test);
        for (String text:new String[]{"Show activity","Hide activity"}) {
            test.runOnMainSync(()->{
                var toggles=new java.util.ArrayList<android.view.View>();
                list.findViewsWithText(toggles,text,android.view.View.FIND_VIEWS_WITH_TEXT);
                check(toggles.size()==1 && toggles.get(0).performClick(),text);
            });
            settle(test);
        }
        check((boolean)end.invoke(chat),"short chat should fit after collapsing activity");
        for (int i=0;i<3;i++) {
            if(i==2) {
                int[] xy=new int[2];
                list.getLocationOnScreen(xy);
                int x=xy[0]+list.getWidth()/2,y=xy[1]+list.getHeight()/4;
                long press=android.os.SystemClock.uptimeMillis();
                int wordX=xy[0]+ui.dp(45),wordY=xy[1]+list.getHeight()/2;
                test.sendPointerSync(android.view.MotionEvent.obtain(press,press,0,wordX,wordY,0));
                Thread.sleep(android.view.ViewConfiguration.getLongPressTimeout()+300);
                test.sendPointerSync(android.view.MotionEvent.obtain(press,android.os.SystemClock.uptimeMillis(),1,wordX,wordY,0));
                settle(test);
                check(ui.selectingMessage(),"long press should select a word");
                long start=android.os.SystemClock.uptimeMillis();
                for (int step=0;step<=12;step++) {
                    android.view.MotionEvent move=android.view.MotionEvent.obtain(start,android.os.SystemClock.uptimeMillis(),
                        step==0?0:step==12?1:2,x,y+Math.min(9,step)*list.getHeight()/24,0);
                    test.sendPointerSync(move);
                    move.recycle();
                    Thread.sleep(28);
                }
                settle(test);
                check(!(boolean)end.invoke(chat),"scrolled away from bottom");
                check(ui.selectingMessage(),"scroll dismissed the selection");
                Object selection=field(ui,"selection").get(ui);
                android.view.ActionMode mode=(android.view.ActionMode)field(selection,"mode").get(selection);
                test.runOnMainSync(()->mode.getMenu().performIdentifierAction(android.R.id.copy,0));
                var clip=ui.getSystemService(android.content.ClipboardManager.class).getPrimaryClip();
                check(clip!=null && "streaming".contentEquals(clip.getItemAt(0).getText()),"wrong word after scroll");
                check(!ui.selectingMessage(),"copy should dismiss the selection");
                long again=android.os.SystemClock.uptimeMillis();
                test.sendPointerSync(android.view.MotionEvent.obtain(again,again,0,wordX,wordY,0));
                Thread.sleep(android.view.ViewConfiguration.getLongPressTimeout()+300);
                test.sendPointerSync(android.view.MotionEvent.obtain(again,android.os.SystemClock.uptimeMillis(),1,wordX,wordY,0));
                settle(test);
                check(ui.selectingMessage(),"second long press should select a word");
                long tap=android.os.SystemClock.uptimeMillis();
                test.sendPointerSync(android.view.MotionEvent.obtain(tap,tap,0,x,y,0));
                test.sendPointerSync(android.view.MotionEvent.obtain(tap,tap+20,1,x,y,0));
                settle(test);
                check(!ui.selectingMessage(),"tap should dismiss the selection");
            }
            JSONObject row=new JSONObject().put("role","assistant").put("id","partial").put("sourceTurn","next")
                .put("streaming",true).put("text",tall.repeat(i+1));
            JSONObject frame=new JSONObject().put("messages",new org.json.JSONArray().put(row));
            FutureTask<Void> append=new FutureTask<>(()->{merge.invoke(chat,frame,false,false);return null;});
            test.runOnMainSync(append);
            append.get();
            settle(test);
            check((boolean)end.invoke(chat)==(i!=2),"follow after collapse, growth or scroll-away step "+i);
        }
    }

    @SuppressWarnings("unchecked")
    // Accept a replayed final row without storing real conversation text in the fixture.
    static void heartbeat(Instrumentation test,String encoded,boolean preview) throws Exception {
        JSONObject reply=new JSONObject(new String(Base64.getUrlDecoder().decode(encoded),java.nio.charset.StandardCharsets.UTF_8));
        MainActivity ui=(MainActivity)test.startActivitySync(new Intent(test.getTargetContext(),MainActivity.class)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
        try {
            FutureTask<Void> render=new FutureTask<>(()->{
                field(ui,"pc").set(ui,new Pc("127.0.0.1:8731","fixture",new byte[]{1,2,3}));
                Class<?> type=Class.forName(MainActivity.class.getName()+"$Chat");
                Constructor<?> ctor=type.getDeclaredConstructor(MainActivity.class,JSONObject.class);
                ctor.setAccessible(true);
                Object chat=ctor.newInstance(ui,new JSONObject().put("id","chat").put("title","Heartbeat"));
                field(ui,"current").set(ui,chat);
                field(chat,"mode").set(chat,"idle");
                ((List<JSONObject>)field(chat,"history").get(chat)).add(reply);
                Method rebuild=type.getDeclaredMethod("rebuildRows");
                rebuild.setAccessible(true);
                rebuild.invoke(chat);
                BaseAdapter rows=(BaseAdapter)field(chat,"rows").get(chat);
                ((TextView)field(chat,"subtitle").get(chat)).setText("Idle");
                rows.notifyDataSetChanged();
                ui.root.removeAllViews();
                ui.flex(ui.root,(LinearLayout)field(chat,"body").get(chat));
                return null;
            });
            test.runOnMainSync(render);
            render.get();
            settle(test);
            FutureTask<Void> verify=new FutureTask<>(()->{
                ArrayList<View> hits=new ArrayList<>();
                ui.root.findViewsWithText(hits,reply.getString("heartbeatSummary"),View.FIND_VIEWS_WITH_TEXT);
                check(hits.size()==1 && hits.get(0).isShown() && ((TextView)hits.get(0)).getCurrentTextColor()==Ui.MUTED,"expected one muted summary");
                return null;
            });
            test.runOnMainSync(verify);
            verify.get();
            if (preview) Thread.sleep(8000);
        } finally { test.runOnMainSync(ui::finish); }
    }

    static void run(Instrumentation test) throws Exception {
        MainActivity ui=(MainActivity)test.startActivitySync(new Intent(test.getTargetContext(),MainActivity.class)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
        Pc pc=new Pc("127.0.0.1:8731","fixture",new byte[]{1,2,3});
        var usage=new FutureTask<Void>(()->{
            UsagePanel panel=new UsagePanel(ui,pc,ui.box(false),()->{});
            try {
                var label=(android.widget.TextView)field(panel,"plan").get(panel);
                var frame=new JSONObject().put("windows",new JSONObject()).put("serverTime",100);
                for(String tier:new String[]{"Free","Go","Plus","Pro 100","Pro 200","Pro 500"}) {
                    panel.showUsage(frame.put("plan",tier));
                    check(("ChatGPT "+tier).contentEquals(label.getText()),"usage plan "+tier);
                }
                frame.remove("plan");
                panel.showUsage(frame);
                check("Plan unknown".contentEquals(label.getText()),"stale usage plan");
            } finally {panel.close();}
            return null;
        });
        test.runOnMainSync(usage);
        usage.get();
        String host=Alerts.key(pc);
        String key=host+"/chat";
        ui.getSharedPreferences("viewed.v1",Activity.MODE_PRIVATE).edit()
            .remove(key).remove("recent/"+key).remove("drawn/"+key).apply();
        NotificationManager manager=ui.getSystemService(NotificationManager.class);
        String channel=Alerts.channels(ui);
        JSONObject completed=new JSONObject().put("title","Fixture thread");
        JSONObject sample=new JSONObject().put("id","chat").put("completion","two").put("completedAt",100000L);
        Alerts.latest(ui).edit().remove(key).remove("at/"+key).remove("read/"+key).remove("pending/"+key).apply();
        JSONObject earlierTurn=new JSONObject().put("id","chat").put("completedAt",99999L)
            .put("completion","00000000-0001-7000-8000-000000000000");
        JSONObject second=new JSONObject(earlierTurn.toString()).put("completion","00000000-0002-7000-8000-000000000000");
        test.runOnMainSync(()->{
            Alerts.observe(ui,host,earlierTurn);
            Alerts.replySeen(ui,pc,"chat",second.optString("completion"));
            Alerts.observe(ui,host,second);
            Alerts.observe(ui,host,earlierTurn);
        });
        check(!Alerts.latest(ui).contains("pending/"+key) && second.optString("completion").equals(Alerts.latest(ui).getString(key,null))
            && Alerts.unreadMillis(ui,host,second,100000000L)==0,"same-second completion already seen before snapshot");
        test.runOnMainSync(()->Alerts.observe(ui,host,sample));
        JSONObject quiet=new JSONObject().put("id","quiet").put("completion","auto").put("completedAt",100000L);
        JSONObject stale=new JSONObject().put("id","quiet").put("silentTurn","other");
        JSONObject silent=new JSONObject().put("id","quiet").put("silentTurn","auto");
        test.runOnMainSync(()->{ Alerts.observe(ui,host,quiet); Alerts.observe(ui,host,stale); });
        check(Alerts.canNotify(ui,host,quiet,100001000L),"other silent turn preserves unread");
        test.runOnMainSync(()->Alerts.observe(ui,host,silent));
        check(Alerts.unreadMillis(ui,host,quiet,100001000L)==0 && !Alerts.canNotify(ui,host,quiet,100001000L),"repair silent dot");
        check(Alerts.canNotify(ui,host,sample,103599999L),"catch up just before one hour");
        check(!Alerts.canNotify(ui,host,sample,103600000L),"skip catch-up at one hour");
        check(!Alerts.canNotify(ui,host,sample,128800000L)
            && Alerts.unreadMillis(ui,host,sample,128800000L)==16*3600000L,"overnight dot without catch-up");
        Notification notification=Alerts.completionNotification(ui,channel,host,"chat",key,completed);
        check(notification.getTimeoutAfter()==0,"delivered notification has no timeout");
        check(Alerts.unreadMillis(ui,host,sample,186399999L)==1,"unread before cutoff");
        check(Alerts.unreadMillis(ui,host,sample,186400000L)==0,"expired at 24h");
        check(Alerts.unreadMillis(ui,host,sample,300000000L)==0,"no stale catch-up");
        check("Fixture thread".equals(notification.extras.getString(Notification.EXTRA_TEXT)),"completion title");
        var defaults=ui.getSharedPreferences("notification.defaults",Activity.MODE_PRIVATE);
        boolean showTitle=defaults.getBoolean("showTitle",false);
        check(notification.visibility==(showTitle?Notification.VISIBILITY_PUBLIC:Notification.VISIBILITY_PRIVATE),"completion visibility");
        // A channel created by an older installation has no stored visibility default.
        if (showTitle) {
            defaults.edit().remove("showTitle").apply();
            try {
                Notification prior=Alerts.completionNotification(ui,Alerts.channels(ui),host,"chat",key,completed);
                check(prior.visibility==Notification.VISIBILITY_PRIVATE,"upgrade exposed chat title");
            } finally {
                defaults.edit().putBoolean("showTitle",true).apply();
            }
        }
        try {
            Alerts.prefs(ui).edit().putString(host+"/chat","one").apply();
            manager.notify("chat",2,notification);
            FutureTask<ListView> setup=new FutureTask<>(()->{
                field(ui,"pc").set(ui,pc);
                Class<?> type=Class.forName(MainActivity.class.getName()+"$Chat");
                Constructor<?> ctor=type.getDeclaredConstructor(MainActivity.class,JSONObject.class);
                ctor.setAccessible(true);
                Object chat=ctor.newInstance(ui,new JSONObject().put("id","chat").put("title","Fixture"));
                field(ui,"current").set(ui,chat);
                field(chat,"head").set(chat,"two");
                field(chat,"turn").set(chat,"two");
                field(chat,"mode").set(chat,"active");
                field(chat,"following").setBoolean(chat,false);
                field(chat,"scrolling").setBoolean(chat,true);
                List<JSONObject> history=(List<JSONObject>)field(chat,"history").get(chat);
                Method rebuild=type.getDeclaredMethod("rebuildRows");
                rebuild.setAccessible(true);
                BaseAdapter rows=(BaseAdapter)field(chat,"rows").get(chat);
                ListView parent=(ListView)field(chat,"list").get(chat);
                history.add(new JSONObject().put("role","user").put("text","Question"));
                history.add(new JSONObject().put("role","assistant").put("text","Answer"));
                history.add(new JSONObject().put("role","assistant").put("text","More"));
                rebuild.invoke(chat);
                var direct=rows.getView(1,null,parent);
                var next=rows.getView(2,null,parent);
                history.add(1,new JSONObject().put("role","activity").put("sourceTurn","example"));
                rebuild.invoke(chat);
                var activity=rows.getView(1,null,parent);
                check(direct.getPaddingTop()==activity.getPaddingTop() && direct.getPaddingTop()<next.getPaddingTop()
                    && direct.getPaddingBottom()==next.getPaddingBottom(),"reply spacing after user message");
                history.set(2,new JSONObject().put("role","user").put("text","Follow up"));
                rebuild.invoke(chat);
                var beforeUser=rows.getView(1,null,parent);
                history.set(1,new JSONObject().put("role","assistant").put("text","Done").put("finalReply",true));
                rebuild.invoke(chat);
                var completedRow=rows.getView(1,null,parent);
                check(beforeUser.getPaddingBottom()==completedRow.getPaddingBottom()
                    && beforeUser.getPaddingBottom()>activity.getPaddingBottom()
                    && beforeUser.getPaddingTop()==activity.getPaddingTop(),"activity spacing before user message");
                JSONObject withFiles=history.get(2).put("attachments",new org.json.JSONArray().put("a.jpg").put("b.jpg"))
                    .put("photos",new org.json.JSONArray("[0,1]"));
                rebuild.invoke(chat);
                var captioned=(LinearLayout)rows.getView(2,null,parent);
                var sentStrip=(LinearLayout)((HorizontalScrollView)captioned.getChildAt(0)).getChildAt(0);
                check(sentStrip.getOrientation()==LinearLayout.HORIZONTAL && sentStrip.getChildCount()==3
                    && sentStrip.getChildAt(1).getLayoutParams().width==ui.dp(8)
                    && captioned.getChildAt(1).getLayoutParams().height==ui.dp(12),"sent photo strip and caption spacing");
                withFiles.put("text"," ");
                rebuild.invoke(chat);
                var filesOnly=(LinearLayout)rows.getView(2,null,parent);
                check(filesOnly.getChildAt(1).getLayoutParams().height==ui.dp(5),"attachment-only spacing");
                history.clear();
                for (String turn:new String[]{"zero","one","two"}) {
                    history.add(new JSONObject().put("sourceTurn",turn).put("id","a-"+turn)
                        .put("role","assistant").put("finalReply",!turn.equals("two")).put("timeMs",123456789L)
                        .put("text",String.join("\n\n",Collections.nCopies(turn.equals("zero")?1:45,turn))));
                }
                rebuild.invoke(chat);
                rows.notifyDataSetChanged();
                ui.root.removeAllViews();
                ui.flex(ui.root,(LinearLayout)field(chat,"body").get(chat));
                ListView list=(ListView)field(chat,"list").get(chat);
                list.setSelectionFromTop(1,0);
                return list;
            });
            test.runOnMainSync(setup);
            ListView list=setup.get();
            settle(test);
            check(Alerts.notificationRead(ui,host,"chat","zero"),"first visible completion");
            check(!Alerts.notificationRead(ui,host,"chat","one") && posted(manager),"partial reply must stay unread");
            checkDot(test,ui,"one",true);
            checkDot(test,ui,"",true);
            Field resumed=field(ui,"resumed");
            resumed.setBoolean(ui,false);
            test.runOnMainSync(()->list.setSelectionFromTop(3,ui.dp(140)));
            settle(test);
            check(!Alerts.notificationRead(ui,host,"chat","one") && posted(manager),"paused chat");
            resumed.setBoolean(ui,true);
            test.runOnMainSync(list::invalidate);
            settle(test);
            check(Alerts.notificationRead(ui,host,"chat","one") && !posted(manager),"visible completion during next turn");
            checkDot(test,ui,"one",false);
            checkDot(test,ui,"two",true);
            checkDot(test,ui,"old",true);
            checkDot(test,ui,"one",true);
            check(!Alerts.canNotify(ui,host,new JSONObject(sample.toString()).put("completion","old"),System.currentTimeMillis()),"late event");
            Alerts.prefs(ui).edit().putString(host+"/chat","two").apply();
            manager.notify("chat",2,notification);
            manager.cancel("chat",2);
            checkDot(test,ui,"two",true);
            checkDot(test,ui,"",true);
            check(!Alerts.notificationRead(ui,host,"chat","one") && !Alerts.notificationRead(ui,host,"chat","two"),"independent reads");
            Alerts.prefs(ui).edit().putString(host+"/chat","two").apply();
            manager.notify("chat",2,notification);
            settle(test);
            test.runOnMainSync(()->Alerts.replySeen(ui,pc,"chat","one"));
            settle(test);
            check(posted(manager),"older reply must not cancel newer notification");
            checkDot(test,ui,"",true);
            // Send closes the inline editor before the network result, as does Cancel.
            test.setInTouchMode(true);
            Object chat=field(ui,"current").get(ui);
            JSONObject prompt=new JSONObject().put("id","prompt").put("role","user")
                .put("text","test").put("timeMs",123456789L).put("sourceTurn","two").put("editable",true);
            Method open=chat.getClass().getDeclaredMethod("editMessage",JSONObject.class,String.class,String.class);
            Method close=chat.getClass().getDeclaredMethod("closeEditor");
            Method rebuild=chat.getClass().getDeclaredMethod("rebuildRows");
            open.setAccessible(true);
            close.setAccessible(true);
            rebuild.setAccessible(true);
            LinearLayout body=(LinearLayout)field(chat,"body").get(chat);
            LinearLayout composer=(LinearLayout)field(chat,"composer").get(chat);
            EditText regular=(EditText)field(chat,"draft").get(chat);
            LinearLayout filesRow=(LinearLayout)field(chat,"fileBar").get(chat);
            HorizontalScrollView tray=(HorizontalScrollView)filesRow.getParent();
            // Apply the running turn's action row before measuring the empty composer.
            FutureTask<Void> syncActions=new FutureTask<>(()->{
                Method refresh=chat.getClass().getDeclaredMethod("buttons");
                refresh.setAccessible(true);
                refresh.invoke(chat);
                return null;
            });
            test.runOnMainSync(syncActions);
            syncActions.get();
            settle(test);
            int emptyHeight=composer.getHeight();
            FutureTask<Void> addFiles=new FutureTask<>(()->{
                var files=(List<Attachment>)field(chat,"files").get(chat);
                files.add(new Attachment("notes.bin",120,null));
                files.add(new Attachment("data.bin",240,null));
                Method show=chat.getClass().getDeclaredMethod("showFiles");
                show.setAccessible(true);
                show.invoke(chat);
                return null;
            });
            test.runOnMainSync(addFiles);
            addFiles.get();
            settle(test);
            check(tray.isShown() && composer.getChildAt(0)==tray && tray.getBottom()<=composer.getChildAt(1).getTop()
                && filesRow.getChildCount()==2,"draft attachments inside composer above input");
            var firstSlot=(FrameLayout)filesRow.getChildAt(0);
            check(filesRow.getChildAt(1).getLeft()-firstSlot.getLeft()-firstSlot.getChildAt(0).getRight()==ui.dp(8),
                "draft attachment gap including remove button space");
            test.runOnMainSync(()->{
                for(int n=0;n<2;n++) ((FrameLayout)filesRow.getChildAt(0)).getChildAt(1).performClick();
            });
            settle(test);
            check(!tray.isShown() && composer.getHeight()==emptyHeight,"empty composer height after attachment removal");
            TextView selector=(TextView)field(chat,"modelButton").get(chat);
            var originalRow=selector.getParent();
            for (int i=0;i<3;i++) {
                boolean attached=i==2;
                FutureTask<EditText> start=new FutureTask<>(()->{
                    field(chat,"scrolling").setBoolean(chat,false);
                    if(attached) {
                        regular.setText("Unsent draft");
                        Object thumbs=field(ui,"thumbnails").get(ui);
                        var cache=(android.util.LruCache<String,android.graphics.Bitmap>)field(thumbs,"decoded").get(thumbs);
                        cache.put("chat/chat/two/prompt/0",swatch(0xffdf5050));
                        cache.put("chat/chat/two/prompt/1",swatch(0xff23a582));
                        cache.put("chat/chat/two/prompt/video/2",swatch(0xffcd9f55));
                        prompt.put("fileRevision","sample").put("photos",new org.json.JSONArray("[0,1]"))
                            .put("videos",new org.json.JSONArray("[2]"))
                            .put("attachments",new org.json.JSONArray().put("sample image.jpg").put("sample image.jpg").put("clip.mp4"));
                    }
                    field(chat,"online").setBoolean(chat,true);
                    field(chat,"desktopAllowsEdit").setBoolean(chat,true);
                    List<JSONObject> history=(List<JSONObject>)field(chat,"history").get(chat);
                    history.clear();
                    history.add(prompt);
                    rebuild.invoke(chat);
                    field(chat,"desktopChoice").set(chat,new ModelPicker.Choice("gpt-6.3-astra","GPT-6.3-Astra","medium","default","Standard"));
                    Method updateLabel=chat.getClass().getDeclaredMethod("updateModelButton");
                    updateLabel.setAccessible(true);
                    updateLabel.invoke(chat);
                    open.invoke(chat,prompt,"test","two");
                    return (EditText)field(chat,"editField").get(chat);
                });
                test.runOnMainSync(start);
                EditText input=start.get();
                settle(test);
                for(int n=0;n<20 && !input.getRootWindowInsets().isVisible(android.view.WindowInsets.Type.ime());n++)
                    Thread.sleep(100);
                settle(test);
                LinearLayout card=(LinearLayout)input.getParent();
                if(i==2) {
                    LinearLayout rows=(LinearLayout)((android.widget.HorizontalScrollView)((LinearLayout)card.getChildAt(0)).getChildAt(1)).getChildAt(0);
                    FrameLayout row=(FrameLayout)rows.getChildAt(0);
                    check("sample image.jpg".contentEquals(((LinearLayout)row.getChildAt(0)).getChildAt(0).getContentDescription())
                        && "test".contentEquals(input.getText()),"sent attachment and caption");
                    test.runOnMainSync(()->row.getChildAt(row.getChildCount()-1).performClick());
                    check(rows.getChildCount()==2 && "test".contentEquals(input.getText()),"detach sent file");
                }
                LinearLayout footer=(LinearLayout)card.getChildAt(card.getChildCount()-1);
                LinearLayout controls=(LinearLayout)footer.getChildAt(1);
                check(selector.getParent()==footer && selector.isShown() && selector.hasOnClickListeners()
                    && selector.getText().toString().contains("Medium") && selector.getWidth()>0
                    && selector.getRight()<=controls.getLeft() && controls.getRight()<=footer.getWidth(),"edit model picker layout");
                if (i==0) {
                    FutureTask<Void> saving=new FutureTask<>(()->{
                        Field mode=field(chat,"mode"),turn=field(chat,"turn"),head=field(chat,"head");
                        Object oldMode=mode.get(chat),oldTurn=turn.get(chat),oldHead=head.get(chat);
                        mode.set(chat,"idle"); turn.set(chat,""); head.set(chat,"two");
                        Method canEdit=chat.getClass().getDeclaredMethod("canEdit");
                        canEdit.setAccessible(true);
                        check((boolean)canEdit.invoke(chat),"edit should be available before model save");
                        field(chat,"applyingModel").setBoolean(chat,true);
                        input.setText("Unsaved revision");
                        controls.getChildAt(2).performClick();
                        check(field(chat,"editField").get(chat)==input && "Unsaved revision".contentEquals(input.getText()),
                            "saving model must preserve revision");
                        field(chat,"applyingModel").setBoolean(chat,false);
                        mode.set(chat,oldMode); turn.set(chat,oldTurn); head.set(chat,oldHead);
                        return null;
                    });
                    test.runOnMainSync(saving);
                    saving.get();
                }
                for(int index:new int[]{0,2}) {
                    TextView button=(TextView)controls.getChildAt(index);
                    TextView reference=(TextView)field(chat,index==0?"queue":"steer").get(chat);
                    check(button.getMinimumHeight()==reference.getMinimumHeight()
                        && button.getMinHeight()==reference.getMinHeight()
                        && button.getPaddingLeft()==reference.getPaddingLeft()
                        && button.getPaddingTop()==reference.getPaddingTop(),"edit action size");
                }
                check(input.getRootWindowInsets().isVisible(android.view.WindowInsets.Type.ime())
                    && input.hasFocus() && ui.getSystemService(android.view.inputmethod.InputMethodManager.class)
                    .isActive(input),"inactive inline editor on attempt "+i+" focus="+input.hasFocus()
                    +" attached="+input.isAttachedToWindow()+" list="+list.getDescendantFocusability()
                    +" current="+ui.getCurrentFocus());
                if(attached) {
                    editAttachments(test,ui,chat,false);
                    int before=list.getHeight();
                    int inset=body.getPaddingBottom();
                    test.runOnMainSync(()->{
                        input.setText("One\nTwo\nThree\nFour\nFive\nSix\nSeven\nEight\nNine");
                        input.setSelection(input.length());
                        body.setPadding(0,0,0,inset+Math.max(0,before-ui.dp(258)));
                    });
                    settle(test);
                    Thread.sleep(600);
                    android.view.View editor=(android.view.View)card.getParent();
                    check(!composer.isShown() && editor.getTop()>=0 && editor.getBottom()<=list.getHeight()
                        && input.canScrollVertically(-1) && input.hasFocus(),"short viewport: "+editor.getTop()
                        +".."+editor.getBottom()+" / "+list.getHeight()+" lines "+input.getMaxLines());
                    test.runOnMainSync(()->body.setPadding(0,0,0,inset));
                    settle(test);
                    check(input.getMaxLines()==6 || list.getHeight()<ui.dp(340),"text height did not recover");
                }
                FutureTask<Object> end=new FutureTask<>(()->close.invoke(chat));
                test.runOnMainSync(end);
                end.get();
                settle(test);
                check(selector.getParent()==originalRow && selector.isShown() && selector.getMaxLines()==1,"model selector not restored");
                if(attached) {
                    check(composer.isShown() && "Unsent draft".contentEquals(regular.getText()),"draft not restored");
                    test.runOnMainSync(()->regular.setText(""));
                }
            }
            test.runOnMainSync(()->{
                ArrayList<android.view.View> actions=new ArrayList<>();
                list.findViewsWithText(actions,"Edit message",android.view.View.FIND_VIEWS_WITH_CONTENT_DESCRIPTION);
                check(actions.isEmpty(),"no edit during active turn");
            });
            FutureTask<EditText> compose=new FutureTask<>(()->{
                JSONObject refresh=new JSONObject().put("headId","one");
                check("Keep".equals(ChatState.suggestion("one","Keep",refresh)),"missing prediction field");
                check("Keep".equals(ChatState.suggestion("one","Keep",refresh.put("suggestion",""))),"empty prediction");
                check(ChatState.suggestion("one","Keep",refresh.put("headId","two")).isEmpty(),"stale prediction");
                check("Next".equals(ChatState.suggestion("one","Keep",refresh.put("suggestion","Next"))),"new prediction");
                String idle=ChatState.status("notLoaded");
                check("Idle".equals(idle),"saved chat status");
                ((TextView)field(chat,"subtitle").get(chat)).setText(idle);
                field(chat,"scrolling").setBoolean(chat,true);
                // Retire the picker's pending loopback refresh before simulating an idle,
                // connected chat. A delayed disconnect would hide the Edit action.
                Method unsubscribe=chat.getClass().getSuperclass().getDeclaredMethod("unsubscribe");
                unsubscribe.setAccessible(true);
                unsubscribe.invoke(chat);
                field(chat,"loading").setBoolean(chat,true);
                field(chat,"online").setBoolean(chat,true);
                field(chat,"mode").set(chat,"notLoaded");
                field(chat,"turn").set(chat,"");
                field(chat,"suggestion").set(chat,"Check the results");
                List<JSONObject> history=(List<JSONObject>)field(chat,"history").get(chat);
                // Keep both action bars in the viewport for the spacing check.
                for(String attr:List.of("photos","videos","attachments","fileRevision")) prompt.remove(attr);
                history.add(new JSONObject().put("role","assistant").put("sourceTurn","two").put("id","answer")
                    .put("text","The tests passed.\n\n[Download the complete package](C:/Users/Test/Documents/CoDirex-0.1.105.zip)").put("finalReply",true).put("timeMs",123456789L)
                    .put("changes",new JSONObject().put("count",3).put("added",48).put("removed",12)));
                rebuild.invoke(chat);
                ((BaseAdapter)field(chat,"rows").get(chat)).notifyDataSetChanged();
                Method buttons=chat.getClass().getDeclaredMethod("buttons");
                buttons.setAccessible(true);
                buttons.invoke(chat);
                EditText draft=(EditText)field(chat,"draft").get(chat);
                TextView model=(TextView)field(chat,"modelButton").get(chat);
                Method update=chat.getClass().getDeclaredMethod("updateModelButton");
                update.setAccessible(true);
                JSONObject settings=new JSONObject().put("model","gpt-6.3-astra").put("effort","high");
                Map<String,ModelPicker.Choice> overrides=(Map<String,ModelPicker.Choice>)field(ui,"turnSettings").get(ui);
                field(chat,"desktopChoice").set(chat,ModelPicker.desktop(settings.put("speed","fast")));
                update.invoke(chat);
                check("GPT-6.3 Astra · High \uFFFC  ›".contentEquals(model.getText()) && hasBolt(model),"desktop fast");
                overrides.put("chat",new ModelPicker.Choice("model","Custom","low","default","Standard"));
                update.invoke(chat);
                check("Custom · Low  ›".contentEquals(model.getText()) && !hasBolt(model),"standard override");
                overrides.remove("chat");
                update.invoke(chat);
                check(hasBolt(model),"restore desktop");
                JSONObject option=new JSONObject("{model:'deepseek-flash',id:'alias',name:'DeepSeek-Flash',defaultEffort:'high',efforts:['low','high','max'],speeds:[{id:'default',name:'Standard'}]}");
                org.json.JSONArray models=new org.json.JSONArray().put(option);
                JSONObject catalog=new JSONObject().put("models",models);
                ModelPicker.Choice missing=ModelPicker.desktop(settings);
                check("Custom · High".equals(ModelPicker.display(missing,models).summary()),"unlisted provider model");
                check(ModelPicker.match(models,"alias")==option,"model alias");
                ModelPicker picker=new ModelPicker(ui,catalog,missing,v->{throw new AssertionError("unexpected override");});
                AlertDialog dialog=(AlertDialog)field(picker,"dialog").get(picker);
                check(!dialog.getButton(AlertDialog.BUTTON_POSITIVE).isEnabled() && field(picker,"selected").get(picker)==null,"silent model substitution");
                dialog.dismiss();
                Method accept=chat.getClass().getDeclaredMethod("acceptModels",org.json.JSONArray.class);
                accept.setAccessible(true);
                overrides.put("chat",missing);
                accept.invoke(chat,models);
                check(!overrides.containsKey("chat"),"stale model override");
                accept.invoke(chat,(Object)null);
                for (String effort:List.of("low","high","max")) {
                    ModelPicker.Choice active=new ModelPicker.Choice("deepseek-flash","DeepSeek-Flash",effort,"default","Standard");
                    ModelPicker form=new ModelPicker(ui,catalog,active,v->check(effort.equals(v.effort()),"wrong effort"));
                    AlertDialog window=(AlertDialog)field(form,"dialog").get(form);
                    check(((TextView)field(form,"reasoning").get(form)).getText().toString().startsWith(ModelPicker.title(effort)),"missing effort");
                    window.getButton(AlertDialog.BUTTON_POSITIVE).performClick();
                }
                draft.requestFocus();
                check("Check the results".contentEquals(draft.getHint()),"missing suggestion");
                draft.append(" ");
                return draft;
            });
            test.runOnMainSync(compose);
            EditText draft=compose.get();
            settle(test);
            test.runOnMainSync(()->{
                for(String label:List.of("Edit message","Branch in new chat")) {
                    ArrayList<android.view.View> actions=new ArrayList<>();
                    list.findViewsWithText(actions,label,android.view.View.FIND_VIEWS_WITH_CONTENT_DESCRIPTION);
                    check(actions.size()==1,label);
                    android.view.View action=actions.get(0);
                    LinearLayout bar=(LinearLayout)action.getParent();
                    android.view.View copy=bar.getChildAt(bar.indexOfChild(action)-1);
                    check("Copy message".contentEquals(copy.getContentDescription()) &&
                        Math.abs(action.getLeft()-copy.getLeft())==ui.dp(36) &&
                        action.getHeight()==ui.dp(42),label+" spacing");
                }
            });
            TextView button=(TextView)field(chat,"modelButton").get(chat);
            check(button.getRight()+((android.view.View)button.getParent()).getLeft()==composer.getWidth()-composer.getPaddingRight(),"model row alignment");
            check("Check the results".contentEquals(draft.getText()),"suggestion not accepted");
            test.runOnMainSync(()->draft.append(" "));
            settle(test);
            check("Check the results ".contentEquals(draft.getText()),"space in draft changed");
            ArrayList<android.view.View> pills=new ArrayList<>();
            test.runOnMainSync(()->ui.root.findViewsWithText(pills,"3 files changed",android.view.View.FIND_VIEWS_WITH_TEXT));
            check(pills.size()==1,"missing per-turn diff");
            android.view.View pill=(android.view.View)pills.get(0).getParent();
            LinearLayout wrapper=(LinearLayout)pill.getParent();
            check(wrapper.getChildAt(wrapper.indexOfChild(pill)-1).getHeight()==ui.dp(16),"diff top gap");
            var attach=(android.view.View)field(chat,"attach").get(chat);
            test.runOnMainSync(()->{
                draft.requestFocus();
                ui.getSystemService(android.view.inputmethod.InputMethodManager.class).showSoftInput(draft,0);
            });
            settle(test);
            int ime=android.view.WindowInsets.Type.ime();
            check(draft.getRootWindowInsets().isVisible(ime),"keyboard before attachment menu");
            boolean supported=field(chat,"supportsFiles").getBoolean(chat);
            field(chat,"supportsFiles").setBoolean(chat,true);
            test.runOnMainSync(attach::performClick);
            settle(test);
            ArrayList<android.view.View> menus=new ArrayList<>();
            test.runOnMainSync(()->{
                for(var root:android.view.inspector.WindowInspector.getGlobalWindowViews())
                    root.findViewsWithText(menus,"Photos & videos",android.view.View.FIND_VIEWS_WITH_TEXT);
            });
            check(menus.size()==1,"main attachment menu missing");
            check(draft.hasFocus() && draft.getRootWindowInsets().isVisible(ime),"attachment menu hid keyboard");
            test.sendKeyDownUpSync(android.view.KeyEvent.KEYCODE_BACK);
            settle(test);
            check(!menus.get(0).isAttachedToWindow() && draft.hasFocus() && draft.getRootWindowInsets().isVisible(ime),
                "Back should dismiss just the attachment menu");
            field(chat,"supportsFiles").setBoolean(chat,supported);
            draftPhoto(test,ui,chat,draft,true);
            test.runOnMainSync(ui::hideKeyboard);
            settle(test);
            draftPhoto(test,ui,chat,draft,false);
            Method result=chat.getClass().getDeclaredMethod("editResult",Pc.class,AlertDialog.class,boolean.class);
            result.setAccessible(true);
            FutureTask<Void> dialogs=new FutureTask<>(()->{
                AlertDialog late=new AlertDialog.Builder(ui).setMessage("Edit not confirmed").show();
                AlertDialog other=new AlertDialog.Builder(ui).setMessage("Other request").show();
                result.invoke(chat,pc,late,false);
                check(late.isShowing(),"unconfirmed edit dismissed");
                result.invoke(chat,pc,late,true);
                check(!late.isShowing() && other.isShowing(),"late confirmation dismissed wrong dialog");
                other.dismiss();
                return null;
            });
            test.runOnMainSync(dialogs);
            dialogs.get();
            ProgressLine line=(ProgressLine)field(chat,"progress").get(chat);
            test.runOnMainSync(()->{
                line.update(true,true);
                check("Compacting context".contentEquals(line.getText()),"compaction precedence");
                line.update(false,true);
                check("Thinking".contentEquals(line.getText()),"fallback");
                line.update(false,false);
            });
            queueDetails(test,ui,chat);
            editAttachments(test,ui,chat,true);
            ListView queued=(ListView)field(chat,"followUps").get(chat);
            Method update=queued.getClass().getDeclaredMethod("update",String.class,org.json.JSONArray.class);
            update.setAccessible(true);
            FutureTask<Void> mixed=new FutureTask<>(()->{
                var history=(List<JSONObject>)field(chat,"history").get(chat);
                BaseAdapter timeline=(BaseAdapter)field(chat,"rows").get(chat);
                int original=history.size();
                Method accepted=chat.getClass().getDeclaredMethod("messageAccepted",String.class,String.class,String.class,List.class);
                accepted.setAccessible(true);
                Method render=chat.getClass().getDeclaredMethod("rebuildRows");
                render.setAccessible(true);
                String priorTurn=(String)field(chat,"turn").get(chat);
                String turn="auto-compact";
                field(chat,"turn").set(chat,turn);
                int beforeSteer=timeline.getCount();
                field(chat,"turn").set(chat,"");
                accepted.invoke(chat,"send-id","","same",List.of(new Attachment("notes.bin",120,null)));
                var sent=(LinearLayout)timeline.getView(beforeSteer,null,new ListView(ui));
                check(sent.getChildAt(0) instanceof HorizontalScrollView,"missing local file strip during send");
                check(timeline.getCount()==beforeSteer+1 && history.size()==original,"send before turn ID");
                field(chat,"turn").set(chat,turn);
                render.invoke(chat);
                check("send-id".equals(((JSONObject)timeline.getItem(beforeSteer)).optString("pendingMessage")),"send lost during compaction");
                history.add(new JSONObject().put("role","user").put("sourceTurn",turn).put("clientId","other").put("text","same"));
                render.invoke(chat);
                check(timeline.getCount()==beforeSteer+2,"unrelated identical message consumed send");
                history.add(new JSONObject().put("role","user").put("sourceTurn",turn).put("clientId","send-id").put("text","same"));
                render.invoke(chat);
                check(timeline.getCount()==beforeSteer+2 && ((Map<?,?>)field(chat,"pendingMessages").get(chat)).isEmpty(),"send echo duplicated");
                history.subList(original,history.size()).clear();
                render.invoke(chat);
                Method answered=chat.getClass().getDeclaredMethod("answerResult",JSONObject.class,org.json.JSONArray.class,String.class);
                answered.setAccessible(true);
                JSONObject req=new JSONObject().put("turnId",turn).put("itemId","async:q").put("requestId","reply-id");
                var pairs=new org.json.JSONArray().put(new JSONObject().put("question","When?").put("answer","Tonight"));
                answered.invoke(chat,req,pairs,"failed");
                check(timeline.getCount()==beforeSteer,"failed answer shown");
                answered.invoke(chat,req,pairs,null);
                render.invoke(chat);
                JSONObject projected=(JSONObject)timeline.getItem(beforeSteer);
                check("When?\nTonight".equals(projected.optString("text")) && projected.has("questionReplies")
                        && history.size()==original,"missing question bubble during compaction");
                View pendingRow=timeline.getView(beforeSteer,null,new ListView(ui));
                history.add(new JSONObject().put("role","user").put("sourceTurn",turn).put("clientId","reply-id")
                        .put("timeMs",System.currentTimeMillis())
                        .put("questionReplies",pairs).put("text","When?\nTonight"));
                render.invoke(chat);
                check(timeline.getCount()==beforeSteer+1 && ((Map<?,?>)field(chat,"pendingMessages").get(chat)).isEmpty(),"answer echo duplicated");
                View sentRow=timeline.getView(beforeSteer,null,new ListView(ui));
                check(footerBaseline(pendingRow,ui.dp(360),"Pending")==footerBaseline(sentRow,ui.dp(360),"Sent "),
                        "status shifted below bubble on confirmation");
                history.subList(original,history.size()).clear();
                render.invoke(chat);
                for (String id:List.of("one","two")) {
                    field(chat,"sending").setBoolean(chat,true);
                    accepted.invoke(chat,id,turn,"same",List.of());
                    check(!field(chat,"sending").getBoolean(chat),"steer ack frees composer");
                    int last=timeline.getCount()-1;
                    check(id.equals(((JSONObject)timeline.getItem(last)).optString("pendingMessage")),"inline steer order");
                    View bubble=timeline.getView(last,null,new ListView(ui));
                    ArrayList<View> hits=new ArrayList<>();
                    bubble.findViewsWithText(hits,"same",View.FIND_VIEWS_WITH_TEXT);
                    bubble.findViewsWithText(hits,"Pending",View.FIND_VIEWS_WITH_TEXT);
                    check(hits.size()==2,"missing pending bubble or status");
                }
                check(timeline.getCount()==beforeSteer+2 && history.size()==original,"pending must stay outside native history");
                var reopen=chat.getClass().getDeclaredConstructor(MainActivity.class,JSONObject.class);
                reopen.setAccessible(true);
                Object reopened=reopen.newInstance(ui,new JSONObject().put("id",field(chat,"id").get(chat)));
                field(reopened,"turn").set(reopened,turn);
                render.invoke(reopened);
                check(((BaseAdapter)field(reopened,"rows").get(reopened)).getCount()==2,"lost pending messages on reopen");
                history.add(new JSONObject().put("role","user").put("sourceTurn","other").put("clientId","one"));
                render.invoke(chat);
                Map<?,?> waiting=(Map<?,?>)field(chat,"pendingMessages").get(chat);
                check(waiting.size()==2,"wrong turn matched");
                for (String id:List.of("one","two")) {
                    history.add(new JSONObject().put("role","user").put("id","server-"+id).put("text","same").put("sourceTurn",turn).put("clientId",id));
                    render.invoke(chat);
                    check(!waiting.containsKey(id) && timeline.getCount()==beforeSteer+3,"duplicate steer on echo");
                }
                history.subList(original,history.size()).clear();
                field(chat,"turn").set(chat,priorTurn);
                render.invoke(chat);
                for (int n=0;n<3;n++) history.add(new JSONObject().put("role","tool")
                    .put("id","call"+n).put("sourceTurn","phase-test").put("text","test")
                    .put("activityGroup",n==0?"other":"local:call1")
                    .put("activitySummary","Validating candidate replays").put("activityPast","Validated candidate replays"));
                Method refresh=chat.getClass().getDeclaredMethod("updateProgress",JSONObject.class);
                refresh.setAccessible(true);
                Object priorActivity=field(chat,"activity").get(chat);
                JSONObject first=history.get(original+1), last=history.get(original+2);
                for(boolean desktopLive:new boolean[]{true,false}) {
                    for(String state:List.of("running","between","waitingOnApproval","waitingOnUserInput","bothPending",
                            "failed","interrupted","declined","cancelled","exit","retryDone","streaming","next","compacting","idle")) {
                        first.put("toolFailed",state.equals("exit")).put("toolStatus",switch(state) {
                            case "failed","interrupted","declined","cancelled" -> state;
                            case "retryDone" -> "failed";
                            default -> "completed";
                        });
                        last.put("activityLive",desktopLive).put("toolStatus",state.equals("running")?"inProgress":"completed");
                        var frame=new org.json.JSONArray().put(first).put(last);
                        if (state.equals("between")) frame.put(new JSONObject().put("role","media").put("sourceTurn","phase-test"));
                        if (state.equals("streaming") || state.equals("next") || state.equals("retryDone"))
                            frame.put(new JSONObject().put("role","assistant").put("streaming",state.equals("streaming")));
                        var page=new JSONObject().put("turnId","phase-test").put("messages",frame)
                            .put("status",state.equals("idle")?"idle":"active").put("compacting",state.equals("compacting"));
                        if (ChatState.pending(state)) page.put("activeFlags",state.equals("bothPending")?
                            new org.json.JSONArray(List.of("waitingOnApproval","waitingOnUserInput")):new org.json.JSONArray().put(state));
                        refresh.invoke(chat,page);
                        rebuild.invoke(chat);
                        android.view.ViewGroup row=(android.view.ViewGroup)timeline.getView(timeline.getCount()-1,null,queued);
                        TextView title=(TextView)row.getChildAt(0);
                        boolean past=List.of("streaming","next","retryDone","idle","compacting").contains(state);
                        boolean live=!past && !ChatState.pending(state);
                        boolean footer=List.of("next","retryDone","compacting").contains(state);
                        check(row.getChildCount()==2 && (title instanceof ProgressLine)==live &&
                            (past?"Validated candidate replays":"Validating candidate replays").contentEquals(title.getText()) &&
                            ((TextView)row.getChildAt(1)).getText().toString().endsWith("2 tool calls") &&
                            (line.getVisibility()==android.view.View.VISIBLE)==footer &&
                            (!footer || (state.equals("compacting")?"Compacting context":"Thinking").contentEquals(line.getText())),
                            "caption and footer "+state+" desktop="+desktopLive);
                    }
                }
                String headline="Checked Chrome connection availability";
                for (String role:List.of("tool","assistant")) {
                    var marker=new JSONObject().put("role",role).put("sourceTurn","browser").put("id","browser")
                        .put("browserComplete",true).put("text",role.equals("tool")?"js":headline);
                    if (role.equals("tool")) marker.put("activityGroup","browser:id").put("activityPast",headline);
                    history.add(marker);
                    refresh.invoke(chat,new JSONObject().put("turnId","browser").put("status","active")
                        .put("messages",new org.json.JSONArray().put(marker)));
                    rebuild.invoke(chat);
                    var display=(android.view.ViewGroup)timeline.getView(timeline.getCount()-1,null,queued);
                    var caption=(TextView)display.getChildAt(0);
                    check(!(caption instanceof ProgressLine) && headline.contentEquals(caption.getText())
                        && display.getChildCount()==(role.equals("tool")?2:1),"browser completion "+role);
                    history.remove(history.size()-1);
                }
                var rawTool=new JSONObject().put("role","tool").put("id","raw").put("sourceTurn","now").put("toolStatus","inProgress");
                var rawPage=new JSONObject().put("turnId","now").put("status","active").put("messages",new org.json.JSONArray().put(rawTool));
                check(ChatState.activity(rawPage).running(rawTool) && !ChatState.activity(rawPage).footer(),"unlabelled tool");
                check(ChatState.activity(rawPage.put("turnId","other")).footer(),"ignore old turn");
                field(chat,"activity").set(chat,priorActivity);
                line.update(false,false);
                history.subList(original,history.size()).clear();
                var cache=(android.util.LruCache<String,android.graphics.Bitmap>)field(field(ui,"thumbnails").get(ui),"decoded").get(field(ui,"thumbnails").get(ui));
                cache.put("chat/chat/three/view/0",swatch(0xff3377cc));
                cache.put("chat/chat/three/view/1",swatch(0xffcc7733));
                history.add(new JSONObject().put("role","user").put("sourceTurn","three").put("id","exe")
                    .put("attachments",new org.json.JSONArray(List.of("setup.exe"))));
                history.add(new JSONObject().put("role","media").put("sourceTurn","three").put("id","view")
                    .put("attachments",new org.json.JSONArray(List.of("first.png","second.png"))));
                rebuild.invoke(chat);
                BaseAdapter rows=(BaseAdapter)field(chat,"rows").get(chat);
                rows.notifyDataSetChanged();
                list.setSelection(rows.getCount()-1);
                var hits=new ArrayList<android.view.View>();
                rows.getView(rows.getCount()-2,null,list).findViewsWithText(hits,"Preview setup.exe",android.view.View.FIND_VIEWS_WITH_CONTENT_DESCRIPTION);
                check(hits.size()==1 && hits.get(0).isClickable(),"sent file card");
                var gallery=rows.getView(rows.getCount()-1,null,list);
                for(String file:List.of("first.png","second.png")) {
                    hits.clear();
                    gallery.findViewsWithText(hits,file,android.view.View.FIND_VIEWS_WITH_CONTENT_DESCRIPTION);
                    check(hits.size()==1 && hits.get(0).isClickable(),"viewed image "+file);
                }
                JSONObject item=new JSONObject().put("id","heic").put("revision","details")
                    .put("photos",new org.json.JSONArray("[0]")).put("attachments",new org.json.JSONArray(List.of("photo 0.heic","setup.exe","paper.pdf","notes.md")))
                    .put("text","photo 0.heic · setup.exe · paper.pdf · notes.md\ntest test").put("caption","test test");
                update.invoke(queued,"chat",new org.json.JSONArray().put(item));
                return null;
            });
            test.runOnMainSync(mixed);
            mixed.get();
            settle(test);
            Thread.sleep(650);
            test.runOnMainSync(()->{
                var hits=new ArrayList<android.view.View>();
                queued.getChildAt(0).findViewsWithText(hits,"photo 0.heic",android.view.View.FIND_VIEWS_WITH_TEXT);
                check(hits.isEmpty(),"duplicated filename");
                for(String text:List.of("setup.exe","paper.pdf","notes.md","test test")) {
                    hits.clear();
                    queued.getChildAt(0).findViewsWithText(hits,text,android.view.View.FIND_VIEWS_WITH_TEXT);
                    check(hits.size()==1 && text.contentEquals(((TextView)hits.get(0)).getText()),"mixed caption or document "+text+" hits="+hits);
                }
            });
            FutureTask<Object> show=new FutureTask<>(()->update.invoke(queued,"chat",new org.json.JSONArray()
                .put(new JSONObject().put("id","held").put("text","Held item"))));
            test.runOnMainSync(show);
            show.get();
            settle(test);
            android.view.View row=queued.getChildAt(0);
            int[] xy=new int[2];
            row.getLocationOnScreen(xy);
            long down=android.os.SystemClock.uptimeMillis();
            int x=xy[0]+row.getWidth()-ui.dp(30),y=xy[1]+row.getHeight()/2;
            test.sendPointerSync(android.view.MotionEvent.obtain(down,down,0,x,y,0));
            try {
                Thread.sleep(android.view.ViewConfiguration.getLongPressTimeout()+350);
                test.runOnMainSync(()->check(queuePanels()==0,"hold opened queue before release"));
            } finally {
                test.sendPointerSync(android.view.MotionEvent.obtain(down,android.os.SystemClock.uptimeMillis(),1,x,y,0));
            }
            settle(test);
            test.runOnMainSync(()->check(queuePanels()==1,"release must click once"));
            test.sendKeyDownUpSync(android.view.KeyEvent.KEYCODE_BACK);
            settle(test);
            long tap=android.os.SystemClock.uptimeMillis();
            test.sendPointerSync(android.view.MotionEvent.obtain(tap,tap,0,x,y,0));
            test.sendPointerSync(android.view.MotionEvent.obtain(tap,android.os.SystemClock.uptimeMillis(),1,x,y,0));
            settle(test);
            test.runOnMainSync(()->check(queuePanels()==1,"tap must click once"));
            test.sendKeyDownUpSync(android.view.KeyEvent.KEYCODE_BACK);
            settle(test);
            followLatest(test,ui,chat,list);
        } finally {
            Alerts.latest(ui).edit().remove(key).remove("at/"+key).remove("read/"+key).remove("pending/"+key).apply();
            manager.cancel("chat",2);
            Alerts.prefs(ui).edit().remove(host+"/chat").apply();
            ui.getSharedPreferences("viewed.v1",0).edit().remove("drawn/"+host+"/chat").apply();
            test.runOnMainSync(ui::finish);
        }
    }
}
