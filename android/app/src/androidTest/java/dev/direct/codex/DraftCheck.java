package dev.direct.codex;

import android.app.*;
import android.content.*;
import android.widget.EditText;
import android.view.*;
import java.util.UUID;

final class DraftCheck {
    static EditText field(View v) {
        if (v instanceof EditText e && e.isShown()) return e;
        if (v instanceof ViewGroup group) for(int i=0;i<group.getChildCount();i++) {
            EditText hit=field(group.getChildAt(i));
            if (hit!=null) return hit;
        }
        return null;
    }
    static void check(Instrumentation test,Activity activity,String expected,String replace) {
        test.waitForIdleSync();
        String[] seen={null};
        test.runOnMainSync(()->{
            EditText text=field(activity.getWindow().getDecorView());
            if (text!=null) {
                seen[0]=text.getText().toString();
                if (replace!=null) text.setText(replace);
            }
        });
        if (!expected.equals(seen[0])) throw new AssertionError("Expected "+expected+", found "+seen[0]);
    }
    static void run(Instrumentation test,Vault vault) throws Exception {
        Context app=test.getTargetContext();
        Pc host=new Pc("127.0.0.1:1","test-a",new byte[]{1});
        Pc other=new Pc("127.0.0.1:2","test-b",new byte[]{2});
        vault.save(other);
        vault.save(host);
        String a=UUID.randomUUID().toString(),b=UUID.randomUUID().toString();
        Intent first=new Intent(app,MainActivity.class).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            .putExtra("computer",Alerts.key(host)).putExtra("thread",a);
        Activity activity=test.startActivitySync(first);
        check(test,activity,"","first text");
        if (Drafts.forComputer(other).containsKey(a)) throw new AssertionError("Computer isolation");
        Drafts.forComputer(other).put(a,"other");
        Notification next=Alerts.completionNotification(app,"test",Alerts.key(host),b,b,new org.json.JSONObject());
        next.contentIntent.send();
        Thread.sleep(500);
        check(test,activity,"","second text");
        Instrumentation.ActivityMonitor monitor=test.addMonitor(MainActivity.class.getName(),null,false);
        test.runOnMainSync(activity::recreate);
        Activity restored=test.waitForMonitorWithTimeout(monitor,5000);
        if(restored==null || restored==activity) throw new AssertionError("Recreation");
        check(test,restored,"second text",null);
        test.runOnMainSync(restored::onBackPressed);
        test.runOnMainSync(()->restored.startActivity(first));
        Thread.sleep(500);
        check(test,restored,"first text","");
        if(Drafts.forComputer(host).containsKey(a)) throw new AssertionError("Explicit clear");
        test.removeMonitor(monitor);
        Alerts.settingsIntent(app).send();
        Thread.sleep(600);
        java.util.ArrayList<View> matches=new java.util.ArrayList<>();
        test.runOnMainSync(()->restored.getWindow().getDecorView().findViewsWithText(matches,
            "Clear file cache",View.FIND_VIEWS_WITH_TEXT));
        if (matches.isEmpty()) throw new AssertionError("Settings did not reuse current Activity");
        test.runOnMainSync(restored::onBackPressed);
        test.runOnMainSync(()->restored.startActivity(first));
        Thread.sleep(400);
        check(test,restored,"",null);
        next.contentIntent.send();
        Thread.sleep(500);
        check(test,restored,"second text",null);
        test.runOnMainSync(restored::finish);
        test.waitForIdleSync();
        vault.forget(host);
        if(!Drafts.forComputer(host).isEmpty() || !"other".equals(Drafts.forComputer(other).get(a)))
            throw new AssertionError("Forget isolation");
        vault.forget(other);
    }
}
