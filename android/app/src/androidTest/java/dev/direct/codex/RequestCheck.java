package dev.direct.codex;

import android.app.Notification;
import android.app.NotificationManager;
import android.content.Context;
import android.service.notification.StatusBarNotification;
import org.json.JSONArray;
import org.json.JSONObject;

final class RequestCheck {
    private static void expect(NotificationManager manager,String channel,String title) throws Exception {
        Thread.sleep(300);
        for (StatusBarNotification entry:manager.getActiveNotifications()) {
            if (!"fixture/thread".equals(entry.getTag()) || entry.getId()!=3) continue;
            Notification n=entry.getNotification();
            if (title==null || !title.equals(n.extras.getString(Notification.EXTRA_TITLE))
                    || !channel.equals(n.getChannelId()) || !"Example".equals(n.extras.getString(Notification.EXTRA_TEXT))
                    || n.contentIntent==null) throw new AssertionError("Wrong request alert: "+n.extras);
            return;
        }
        if (title!=null) throw new AssertionError("Missing "+title);
    }
    static void run(Context c) throws Exception {
        String channel=Alerts.channels(c);
        NotificationManager manager=c.getSystemService(NotificationManager.class);
        JSONObject row=new JSONObject().put("title","Example").put("status","idle");
        Alerts.updateRequest(c,channel,"fixture","thread",row,false);
        row.put("status","active").put("activeFlags",new JSONArray().put("waitingOnUserInput"))
            .put("inputKeys",new JSONArray().put("one"));
        Alerts.updateRequest(c,channel,"fixture","thread",row,true);
        Alerts.updateRequest(c,channel,"fixture","thread",row,false);
        expect(manager,channel,null);
        row.put("inputKeys",new JSONArray().put("two"));
        Alerts.updateRequest(c,channel,"fixture","thread",row,false);
        expect(manager,channel,"Needs input");
        manager.cancel("fixture/thread",3);
        Alerts.updateRequest(c,channel,"fixture","thread",row,false);
        expect(manager,channel,null);
        row.getJSONArray("activeFlags").put("waitingOnApproval");
        row.getJSONArray("inputKeys").put("approval");
        Alerts.updateRequest(c,channel,"fixture","thread",row,false);
        expect(manager,channel,"Needs approval and input");
        row.put("activeFlags",new JSONArray().put("waitingOnApproval")).put("inputKeys",new JSONArray().put("approval"));
        Alerts.updateRequest(c,channel,"fixture","thread",row,false);
        expect(manager,channel,"Needs approval");
        row.put("status","idle");
        Alerts.updateRequest(c,channel,"fixture","thread",row,false);
        expect(manager,channel,null);
    }
}
