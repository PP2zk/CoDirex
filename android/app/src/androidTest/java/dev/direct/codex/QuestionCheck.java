package dev.direct.codex;

import android.app.*;
import android.content.Intent;
import android.view.*;
import android.widget.*;
import java.lang.reflect.Field;
import java.util.*;
import java.util.concurrent.FutureTask;
import org.json.*;

final class QuestionCheck {
    private static Dialog dialog(Questions q) throws Exception {
        Field f=Questions.class.getDeclaredField("dialog");
        f.setAccessible(true);
        return (Dialog)f.get(q);
    }
    private static <T extends View> T find(View v,Class<T> type,String text) {
        if (type.isInstance(v) && (text==null || text.contentEquals(((TextView)v).getText()))) return type.cast(v);
        if (v instanceof ViewGroup g) for(int i=0;i<g.getChildCount();i++) {
            T match=find(g.getChildAt(i),type,text);
            if (match!=null) return match;
        }
        return null;
    }
    private static void check(boolean ok) { if (!ok) throw new AssertionError("Unexpected question state"); }
    static void run(Instrumentation test) throws Exception {
        MainActivity ui=(MainActivity)test.startActivitySync(new Intent(test.getTargetContext(),MainActivity.class)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
        JSONArray forms=new JSONArray("[{id:'async:call',turnId:'t',questions:["+
            "{id:'a',question:'Which tests should I run?',isOther:true,options:[{label:'Unit tests'},{label:'All tests'}]},"+
            "{id:'b',question:'Where should I save the report?'}]}]");
        List<JSONObject> sent=new ArrayList<>();
        FutureTask<Questions> open=new FutureTask<>(()->{
            Questions q=new Questions(ui,sent::add);
            ui.root.removeAllViews();
            ui.fill(ui.root,q.card);
            check(q.update(forms,"t"));
            q.card.performClick();
            return q;
        });
        test.runOnMainSync(open);
        Questions q=open.get();
        test.waitForIdleSync();
        FutureTask<Void> answer=new FutureTask<>(()->{
            Dialog dialog=dialog(q);
            View sheet=dialog.getWindow().getDecorView();
            TextView submit=find(sheet,TextView.class,"Submit");
            submit.performClick();
            check(sent.isEmpty());
            find(sheet,RadioButton.class,"All tests").performClick();
            List<EditText> fields=new ArrayList<>();
            EditText typed=find(sheet,EditText.class,null);
            ViewGroup parent=(ViewGroup)typed.getParent();
            for (int i=0;i<parent.getChildCount();i++) if (parent.getChildAt(i) instanceof EditText e) fields.add(e);
            fields.get(1).setText("reports");
            q.connected(false);
            check(!submit.isEnabled());
            q.update(forms,"t");
            check(dialog==dialog(q));
            submit.performClick();
            check(!submit.isEnabled() && sent.size()==1);
            JSONObject values=sent.get(0).getJSONObject("answers");
            check("All tests".equals(values.getString("a")) && "reports".equals(values.getString("b")));
            JSONArray projected=q.pendingReplies(sent.get(0));
            check(projected.length()==2 && "All tests".equals(projected.getJSONObject(0).getString("answer"))
                    && "reports".equals(projected.getJSONObject(1).getString("answer")));
            q.result("t/async:call",null);
            check(!q.update(forms,"t") && !dialog.isShowing());
            forms.getJSONObject(0).put("id","rpc:1").getJSONArray("questions").remove(1);
            check(q.update(forms,"t"));
            check(q.pendingReplies(new JSONObject().put("itemId","rpc:1").put("turnId","t").put("answers",values))==null);
            q.card.performClick();
            check(dialog(q).isShowing());
            check(!q.update(null,"t") && dialog(q)==null && sent.size()==1);
            JSONArray pairs=new JSONArray()
                .put(new JSONObject().put("question","Which tests should I run?").put("answer","All tests"))
                .put(new JSONObject().put("question","Where should I save the report?").put("answer","reports"));
            LinearLayout bubble=(LinearLayout)Questions.replyBubble(ui,pairs);
            check(bubble.getChildCount()==7 && Questions.replyBubble(ui,null)==null);
            check(((TextView)bubble.getChildAt(0)).getCurrentTextColor()!=((TextView)bubble.getChildAt(2)).getCurrentTextColor());
            check("All tests".contentEquals(((TextView)bubble.getChildAt(2)).getText()));
            check("Where should I save the report?".contentEquals(((TextView)bubble.getChildAt(4)).getText()));
            check("reports".contentEquals(((TextView)bubble.getChildAt(6)).getText()));
            ui.finish();
            return null;
        });
        test.runOnMainSync(answer);
        answer.get();
    }
}
