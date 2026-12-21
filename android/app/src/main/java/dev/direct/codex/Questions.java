package dev.direct.codex;

import android.app.Dialog;
import android.content.res.ColorStateList;
import android.graphics.drawable.ColorDrawable;
import android.text.InputType;
import android.view.*;
import android.widget.*;
import java.util.*;
import java.util.function.Consumer;
import org.json.*;
import static dev.direct.codex.Ui.*;

// A separate form, never a composer draft or an approval.
final class Questions {
    private final Ui ui;
    private final Consumer<JSONObject> send;
    final LinearLayout card;
    private final TextView title,preview;
    private final Set<String> sent=new HashSet<>();
    private String key="";
    private JSONObject form;
    private Dialog dialog;
    private TextView submit,error;
    private boolean busy,online;

    Questions(Ui ui,Consumer<JSONObject> send) {
        this.ui=ui;
        this.send=send;
        card=ui.box(true);
        ui.clickable(card,PALE,18,this::open);
        ui.padding(card,14,10);
        LinearLayout summary=ui.flex(card,ui.box(false));
        title=ui.fill(summary,ui.single("",13,GREEN,true));
        ui.gap(summary,3);
        preview=ui.fill(summary,ui.single("",15,TEXT,false));
        ui.gap(card,12);
        card.addView(ui.label("Answer  ›",15,GREEN,true));
        card.setVisibility(View.GONE);
    }

    static View replyBubble(Ui ui,JSONArray replies) {
        if (replies==null || replies.length()==0) return null;
        LinearLayout bubble=ui.box(false);
        bubble.setBackground(ui.shape(PALE,21,0));
        ui.padding(bubble,16,12);
        int textWidth=Math.max(ui.dp(140),Math.round(ui.root.getWidth()*.72f)-ui.dp(32));
        for (int i=0;i<replies.length();i++) {
            JSONObject pair=replies.optJSONObject(i);
            if (pair==null || pair.optString("question").isEmpty() || pair.optString("answer").isEmpty()) return null;
            if (i>0) ui.gap(bubble,12);
            TextView question=ui.add(bubble,ui.label(pair.optString("question"),16,0xff536561,false),WRAP,WRAP,0);
            question.setMaxWidth(textWidth);
            ui.selectableMessage(question);
            ui.gap(bubble,9);
            TextView answer=ui.add(bubble,ui.label(pair.optString("answer"),16,TEXT,false),WRAP,WRAP,0);
            answer.setMaxWidth(textWidth);
            ui.selectableMessage(answer);
        }
        return bubble;
    }

    static String key(JSONObject p) {return p.optString("turnId")+"/"+p.optString("id");}
    void close() {
        if (dialog!=null) dialog.dismiss();
        dialog=null;
    }
    void connected(boolean active) {
        online=active;
        ui.enabled(card,online && !busy);
        if (submit!=null) {
            ui.enabled(submit,online && !busy);
            submit.setText(!online?"Reconnecting…":busy?"Submitting…":"Submit");
        }
    }
    boolean update(JSONArray pending,String turn) {
        JSONObject next=null;
        for (int i=0;pending!=null && i<pending.length();i++) {
            JSONObject p=pending.optJSONObject(i);
            if (p!=null && !turn.isEmpty() && turn.equals(p.optString("turnId")) && !sent.contains(key(p))
                    && p.optJSONArray("questions")!=null && p.optJSONArray("questions").length()>0) {
                next=p;
                break;
            }
        }
        String nextKey=next==null?"":key(next);
        if (!key.equals(nextKey)) {
            close();
            form=next;
            key=nextKey;
            busy=false;
            submit=error=null;
            card.setVisibility(form==null?View.GONE:View.VISIBLE);
            if (form!=null) {
                JSONArray items=form.optJSONArray("questions");
                title.setText(items.length()==1?"Agent question":items.length()+" agent questions");
                preview.setText(items.optJSONObject(0).optString("question"));
            }
        }
        connected(true);
        return form!=null;
    }
    // Snapshot the submitted form before a server refresh can replace it.
    // Desktop RPC answers do not produce user messages.
    JSONArray pendingReplies(JSONObject request) {
        if (form==null || !request.optString("itemId").startsWith("async:") ||
                !key.equals(request.optString("turnId")+"/"+request.optString("itemId"))) return null;
        JSONArray items=form.optJSONArray("questions"), replies=new JSONArray();
        JSONObject values=request.optJSONObject("answers");
        if (values==null) return null;
        for (int i=0;i<items.length();i++) {
            JSONObject item=items.optJSONObject(i);
            if (item==null || item.optBoolean("isSecret")) return null;
            String id=item.optString("id"), value=values.optString(id);
            if (value.isEmpty()) return null;
            Map<String,String> pair=new HashMap<>();
            pair.put("questionItemId",id);
            pair.put("question",item.optString("question"));
            pair.put("answer",value);
            replies.put(new JSONObject(pair));
        }
        return replies;
    }

    void result(String submitted,String failure) {
        if (failure==null) sent.add(submitted);
        if (!key.equals(submitted)) return;
        if (failure==null) {
            close();
            card.setVisibility(View.GONE);
        } else {
            busy=false;
            error.setText(failure);
            error.setVisibility(View.VISIBLE);
            connected(online);
        }
    }

    private void open() {
        if (form==null || busy || !online) return;
        if (dialog!=null) {dialog.show();return;}
        dialog=new Dialog(ui);
        dialog.requestWindowFeature(Window.FEATURE_NO_TITLE);
        LinearLayout body=ui.box(false);
        body.setBackgroundResource(R.drawable.popup_background);
        ui.padding(body,20,18);
        JSONArray items=form.optJSONArray("questions");
        ui.fill(body,ui.label(items.length()==1?"Agent question":"Agent questions",20,TEXT,true));
        ui.gap(body,12);
        ScrollView scroll=ui.add(body,new ScrollView(ui),FULL,WRAP,1);
        LinearLayout fields=ui.box(false);
        scroll.addView(fields,FULL,WRAP);
        List<Answer> answers=new ArrayList<>();
        boolean secret=false;
        for (int i=0;i<items.length();i++) {
            JSONObject q=items.optJSONObject(i);
            if (i>0) { ui.gap(fields,18);ui.line(fields);ui.gap(fields,18); }
            String header=q.optString("header");
            if (items.length()>1) header=(i+1)+" of "+items.length()+(header.isEmpty()?"":"  ·  "+header);
            if (!header.isEmpty()) {ui.fill(fields,ui.label(header,13,GREEN,true));ui.gap(fields,5);}
            ui.fill(fields,ui.label(q.optString("question"),16,TEXT,true));
            ui.gap(fields,8);
            answers.add(new Answer(fields,q));
            secret|=q.optBoolean("isSecret");
        }
        ui.gap(body,12);
        error=ui.fill(body,ui.label("",14,RED,false));
        error.setVisibility(View.GONE);
        LinearLayout actions=ui.fill(body,ui.box(true));
        ui.flex(actions,ui.button("Later",FAINT,TEXT,dialog::dismiss));
        ui.gap(actions,10);
        submit=ui.flex(actions,ui.button("Submit",GREEN,WHITE,()->{
            if (busy || !online || form==null) return;
            try {
                JSONObject values=new JSONObject();
                for (Answer answer:answers) {
                    String value=answer.value();
                    if (value.trim().isEmpty()) {
                        error.setText("Please answer every question.");
                        error.setVisibility(View.VISIBLE);
                        scroll.smoothScrollTo(0,answer.group.getTop());
                        return;
                    }
                    values.put(answer.id,value);
                }
                JSONObject request=new JSONObject().put("turnId",form.getString("turnId"))
                    .put("itemId",form.getString("id")).put("answers",values)
                    .put("requestId",UUID.randomUUID().toString());
                busy=true;
                error.setVisibility(View.GONE);
                connected(online);
                send.accept(request);
            } catch(JSONException e) {error.setText("Invalid question.");error.setVisibility(View.VISIBLE);}
        }));
        Window w=dialog.getWindow();
        w.setBackgroundDrawable(new ColorDrawable(0));
        if (secret) w.addFlags(WindowManager.LayoutParams.FLAG_SECURE);
        w.setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE);
        dialog.setContentView(body);
        dialog.show();
        w.setLayout(Math.min(ui.dp(510),ui.getResources().getDisplayMetrics().widthPixels-ui.dp(32)),WRAP);
    }

    private final class Answer {
        final String id;
        final RadioGroup group=new RadioGroup(ui);
        EditText text;
        Answer(LinearLayout parent,JSONObject q) {
            id=q.optString("id");
            ui.fill(parent,group);
            JSONArray options=q.optJSONArray("options");
            boolean choices=options!=null && options.length()>0;
            for (int i=0;choices && i<options.length();i++) {
                JSONObject option=options.optJSONObject(i);
                String label=option.optString("label"),desc=option.optString("description");
                RadioButton button=new RadioButton(ui);
                button.setId(View.generateViewId());
                button.setTag(label);
                button.setText(desc.isEmpty()?label:label+"\n"+desc);
                button.setTextColor(TEXT);
                button.setTextSize(15);
                button.setButtonTintList(ColorStateList.valueOf(GREEN));
                button.setMinHeight(ui.dp(46));
                ui.padding(button,6,6);
                group.addView(button,FULL,WRAP);
            }
            group.setOnCheckedChangeListener((g,checked)->{
                if (checked!=-1 && text!=null) text.clearFocus();
            });
            if (!choices || q.optBoolean("isOther")) {
                text=ui.fill(parent,ui.field(choices?"Or type your answer":"Type your answer",true));
                text.setBackground(ui.shape(FAINT,12,LINE));
                if (q.optBoolean("isSecret")) text.setInputType(InputType.TYPE_CLASS_TEXT|InputType.TYPE_TEXT_VARIATION_PASSWORD);
                text.setOnFocusChangeListener((v,focus)->{if(focus)group.clearCheck();});
                text.setOnClickListener(v->group.clearCheck());
            }
        }
        String value() {
            int selected=group.getCheckedRadioButtonId();
            if (selected!=-1) return (String)group.findViewById(selected).getTag();
            return text==null?"":text.getText().toString();
        }
    }
}
