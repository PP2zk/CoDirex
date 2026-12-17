package dev.direct.codex;

import android.app.Instrumentation;
import android.content.Intent;
import android.os.Bundle;
import android.os.SystemClock;
import android.widget.ListView;
import java.lang.reflect.*;
import java.util.concurrent.*;
import org.json.JSONObject;

// On a disposable emulator, time the first draw and the end of automatic paging.
// The test server must be a loopback fixture, never the user's paired PC.
final class HistoryTiming {
    static Field field(Object obj,String name) throws Exception {
        for(Class<?> c=obj.getClass();c!=null;c=c.getSuperclass()) {
            try { Field f=c.getDeclaredField(name); f.setAccessible(true); return f; }
            catch(NoSuchFieldException ignored) {}
        }
        throw new NoSuchFieldException(name);
    }
    static String run(Instrumentation test,Bundle args) throws Exception {
        String host=args.getString("fixture");
        if (!host.startsWith("127.0.0.1:")) throw new IllegalArgumentException();
        Pc pc=new Pc(host,args.getString("token"),java.util.Base64.getUrlDecoder().decode(args.getString("pin")));
        MainActivity ui=(MainActivity)test.startActivitySync(new Intent(test.getTargetContext(),MainActivity.class)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
        try {
            test.waitForIdleSync();
            CountDownLatch done=new CountDownLatch(1);
            long[] times=new long[2];
            FutureTask<Void> task=new FutureTask<>(()->{
                field(ui,"pc").set(ui,pc);
                Method home=MainActivity.class.getDeclaredMethod("home");
                home.setAccessible(true);
                home.invoke(ui);
                Class<?> type=Class.forName(MainActivity.class.getName()+"$Chat");
                Constructor<?> ctor=type.getDeclaredConstructor(MainActivity.class,JSONObject.class);
                ctor.setAccessible(true);
                long start=SystemClock.elapsedRealtime();
                Object chat=ctor.newInstance(ui,new JSONObject().put("id",args.getString("timing")));
                ListView list=(ListView)field(chat,"list").get(chat);
                TurnPager pager=(TurnPager)field(chat,"pager").get(chat);
                Field history=field(chat,"history");
                String[] firstIds={""};
                list.getViewTreeObserver().addOnDrawListener(()->{
                    int end=list.getCount()-list.getFooterViewsCount();
                    if (end<=list.getHeaderViewsCount() || list.getChildCount()==0 ||
                        list.getFirstVisiblePosition()>=end || list.getLastVisiblePosition()<list.getHeaderViewsCount()) return;
                    long elapsed=SystemClock.elapsedRealtime()-start;
                    if(times[0]==0) times[0]=elapsed;
                    try {
                        if (args.containsKey("expectHead") && firstIds[0].isEmpty()) {
                            java.util.List<?> entries=(java.util.List<?>)history.get(chat);
                            StringBuilder ids=new StringBuilder();
                            for(Object entry:entries) ids.append(((JSONObject)entry).optString("id")).append(",");
                            firstIds[0]=ids.toString();
                            if(!firstIds[0].equals(args.getString("expectHead")))
                                throw new AssertionError("Unexpected first draw: "+firstIds[0]);
                        }
                        if(times[1]==0 && pager.remaining==0) {
                            times[1]=elapsed;
                            done.countDown();
                        }
                    } catch(IllegalAccessException ex) {throw new AssertionError(ex);}
                });
                Method show=MainActivity.class.getDeclaredMethod("show",type.getSuperclass().getSuperclass());
                show.setAccessible(true);
                show.invoke(ui,chat);
                return null;
            });
            test.runOnMainSync(task);
            task.get();
            if(!done.await(40,TimeUnit.SECONDS)) throw new AssertionError("History timeout, first draw "+times[0]);
            return "first="+times[0]+"ms fill="+times[1]+"ms";
        } finally {test.runOnMainSync(ui::finish);}
    }
}
