package dev.direct.codex;

import android.app.AlertDialog;
import android.graphics.*;
import android.view.View;
import android.widget.*;
import java.util.function.BiConsumer;
import org.json.*;
import static dev.direct.codex.Ui.*;

final class ChatAccess {
    final View shield;
    final TextView card;
    private final Ui ui;
    private final BiConsumer<String,JSONObject> send;
    private AlertDialog review,settings;
    private JSONObject pending;
    private String turn="",busy="";
    private boolean checking;

    private String project, selected="", inherited="", inheritedLabel="";
    private boolean openWhenReady;
    private JSONObject draftMenu;
    private long loadedAt;
    private int generation;

    private View icon(String key) {
        return new View(ui) {
            final Paint stroke=new Paint(Paint.ANTI_ALIAS_FLAG);
            final Path path=new Path();
            {
                stroke.setStyle(Paint.Style.STROKE);
                stroke.setStrokeWidth(1.8f);
                stroke.setStrokeJoin(Paint.Join.ROUND);
                stroke.setStrokeCap(Paint.Cap.ROUND);
            }
            @Override protected void onDraw(Canvas c) {
                String mode=key==null?selected:key;
                if(project!=null && mode.isEmpty())mode=inherited;
                path.rewind();
                stroke.setColor(mode.equals("full")?0xff946100:MUTED);
                if(mode.equals("default")) {
                    path.moveTo(4,14); path.lineTo(4,7);
                    path.cubicTo(4,5,7,5,7,7); path.lineTo(7,11);
                    path.moveTo(7,7); path.lineTo(7,4); path.cubicTo(7,2,10,2,10,4); path.lineTo(10,10);
                    path.moveTo(10,4); path.cubicTo(10,1,13,1,13,4); path.lineTo(13,10);
                    path.moveTo(13,5); path.cubicTo(13,3,16,3,16,5); path.lineTo(16,12);
                    path.moveTo(11,17); path.quadTo(12,13,16,12); path.lineTo(16,10);
                    path.cubicTo(16,7,20,7,20,10); path.lineTo(20,14);
                    path.cubicTo(20,25,4,25,4,14);
                } else if(mode.equals("full")) {
                    path.moveTo(11,4); path.quadTo(12,2,13,4); path.lineTo(22,19);
                    path.quadTo(23,21,21,21); path.lineTo(3,21); path.quadTo(1,21,2,19); path.close();
                    path.moveTo(12,10); path.lineTo(12,14); path.moveTo(12,17); path.lineTo(12,17.2f);
                } else {
                    path.moveTo(12,2); path.lineTo(21,6); path.lineTo(20,14);
                    path.quadTo(19,19,12,22); path.quadTo(5,19,4,14);
                    path.lineTo(3,6); path.close();
                    if(mode.equals("auto")) {
                        path.moveTo(8,12); path.lineTo(11,15); path.lineTo(16,9);
                    } else if(mode.equals("read") || mode.equals("read-never")) {
                        path.addRoundRect(8,10,16,16,1,1,Path.Direction.CW);
                        path.moveTo(10,10); path.lineTo(10,9); path.cubicTo(10,6,14,6,14,9); path.lineTo(14,10);
                    }
                }
                float scale=ui.dp(22)/24f;
                c.save();c.translate(getWidth()/2f,getHeight()/2f);
                c.scale(scale,scale);c.translate(-12,-12);c.drawPath(path,stroke);c.restore();
            }
        };
    }

    void newProject(String id) {
        if(!id.equals(project)) {
            close();
            project=id;
            inherited=inheritedLabel="";
            select("","Computer default");
        }
        if(draftMenu==null && !checking)request("new","","");
    }

    String selectedProfile() {return selected;}

    void reflectMode(String mode) {
        if(project!=null || selected.equals(mode))return;
        select(mode,switch(mode) {
            case "default" -> "Default permissions";
            case "read" -> "Read only";
            case "read-never" -> "Read only (no prompts)";
            case "auto" -> "Auto-review";
            case "full" -> "Full access";
            default -> "Custom or unknown";
        });
    }

    private void select(String mode,String name) {
        selected=mode;
        shield.invalidate();
        if(project!=null && mode.isEmpty() && !inheritedLabel.isEmpty())name+=" · "+inheritedLabel;
        shield.setContentDescription("Chat permissions · "+name);
    }

    ChatAccess(Ui ui,BiConsumer<String,JSONObject> send) {
        this.ui=ui;
        this.send=send;
        shield=icon(null);
        shield.setContentDescription("Chat permissions");
        ui.clickable(shield,0,24,()->{
            if(project==null) {request("modes","","");return;}
            if(draftMenu!=null && android.os.SystemClock.elapsedRealtime()-loadedAt<15000) {
                showModes(draftMenu);
                return;
            }
            openWhenReady=true;
            request("new","","");
        });
        card=ui.button("Review approval  ›",PALE,GREEN,this::reviewRequest);
        card.setVisibility(View.GONE);
    }

    void close() {
        generation++;
        openWhenReady=false;
        draftMenu=null;
        if(review!=null) review.dismiss();
        if(settings!=null) settings.dismiss();
        card.setVisibility(View.GONE);
        pending=null;
        checking=false;
    }

    boolean update(JSONArray list,String turnId) {
        JSONObject next=list==null || turnId.isEmpty()?null:list.optJSONObject(0);
        if (review!=null && (next==null || pending==null || !turn.equals(turnId) ||
            !next.optString("id").equals(pending.optString("id")))) review.dismiss();
        pending=next;
        turn=turnId;
        card.setVisibility(next==null?View.GONE:View.VISIBLE);
        if(next==null)return false;
        boolean answering=busy.equals(next.optString("id"));
        card.setText(answering?"Submitting…":next.optString("title")+"   Review  ›");
        ui.enabled(card,!answering);
        return true;
    }

    private void reviewRequest() {
        JSONObject req=pending;
        String expected=turn;
        if(req==null)return;
        review=new AlertDialog.Builder(ui).setTitle(req.optString("title"))
            .setMessage(req.optString("details"))
            .setNegativeButton("Deny",(d,w)->decide(expected,req,"deny"))
            .setNeutralButton("Later",null)
            .setPositiveButton("Allow",(d,w)->decide(expected,req,"allow")).show();
    }

    private void decide(String expected,JSONObject req,String action) {
        String id=req.optString("id");
        if(pending==null || !expected.equals(turn) || !id.equals(pending.optString("id")) || id.equals(busy))return;
        try {
            busy=id;
            ui.enabled(card,false);
            card.setText("Submitting…");
            send.accept("/approval",new JSONObject().put("itemId",id).put("turnId",expected).put("action",action));
        } catch(JSONException e){throw new IllegalStateException(e);}
    }

    private void request(String action,String profile,String current) {
        if(checking)return;
        checking=true;
        try {
            send.accept("/permissions",new JSONObject().put("action",action).put("profile",profile)
                .put("previousProfile",current).put("projectId",project).put("requestId",Integer.toString(++generation)));
        } catch(JSONException e){throw new IllegalStateException(e);}
    }

    void complete(String path,JSONObject request,JSONObject result,String error) {
        if(path.equals("/approval")) {
            if(busy.equals(request.optString("itemId"))) {
                busy="";
                if(pending!=null && pending.optString("id").equals(request.optString("itemId"))) {
                    card.setVisibility(View.GONE);
                    pending=null;
                }
            }
            if(error!=null) ui.toast(error);
            return;
        }
        if(!Integer.toString(generation).equals(request.optString("requestId")))return;
        checking=false;
        if(project!=null) {
            boolean open=openWhenReady;
            openWhenReady=false;
            draftMenu=result;
            loadedAt=android.os.SystemClock.elapsedRealtime();
            inherited=result==null?"":result.optString("defaultMode");
            inheritedLabel=inherited.isEmpty()?"Unavailable":"Custom";
            JSONArray choices=result==null?null:result.optJSONArray("modes");
            for(int i=0;choices!=null && i<choices.length();i++){
                JSONObject choice=choices.optJSONObject(i);
                if(choice!=null && !inherited.isEmpty() && inherited.equals(choice.optString("id"))) {
                    inheritedLabel=choice.optString("label");
                    break;
                }
            }
            if(selected.isEmpty())select("","Computer default");
            if(!open)return;
        }
        if(error!=null) {ui.toast(error);return;}
        if(result.optBoolean("ok")) {ui.toast("Chat permission update submitted.");return;}
        if(result.optBoolean("needsLoad")) {
            settings=new AlertDialog.Builder(ui).setTitle("Chat permissions")
                .setMessage("Load this chat on the computer to read its permissions? No message will be sent.")
                .setPositiveButton("Load",(d,w)->request("loadModes","",""))
                .setNegativeButton("Cancel",null).show();
            return;
        }
        showModes(result);
    }

    private void showModes(JSONObject result) {
        JSONArray modes=result.optJSONArray("modes");
        if(modes==null){ui.toast("Update CoDirex on the computer to choose permissions.");return;}
        String current=project==null?result.optString("current"):selected;
        LinearLayout content=ui.box(false);
        ui.padding(content,14,8);
        boolean idle=result.optBoolean("idle");
        if(!idle)ui.fill(content,ui.label("Wait for the chat to be idle to change access.",14,MUTED,false));
        if(project==null && current.isEmpty()) {
            select("","Custom");
            ui.fill(content,ui.label("Current permissions are custom.",14,MUTED,false));
        }
        if(project!=null)option(content,"","Computer default",inheritedLabel,
            true,true,current,"");
        for(int i=0;i<modes.length();i++) {
            JSONObject v=modes.optJSONObject(i);
            if(v==null)continue;
            option(content,v.optString("id"),v.optString("label"),v.optString("description"),
                v.optBoolean("allowed"),idle,current,result.optString("revision"));
        }
        ScrollView scroll=new ScrollView(ui);
        scroll.addView(content);
        settings=new AlertDialog.Builder(ui).setTitle("Chat permissions").setView(scroll).setNegativeButton("Close",null).show();
    }

    private void option(LinearLayout content,String id,String name,String details,boolean allowed,boolean idle,
                        String current,String revision) {
        boolean active=id.equals(current);
        if(active)select(id,name);
        LinearLayout row=ui.fill(content,ui.box(true));
        ui.padding(row,6,10);
        ui.add(row,icon(id),ui.dp(26),ui.dp(30),0);
        ui.gap(row,10);
        LinearLayout labels=ui.flex(row,ui.box(false));
        ui.fill(labels,ui.label(name+(allowed?"":" · Restricted"),16,TEXT,true));
        if(!details.isEmpty())ui.fill(labels,ui.label(details,13,MUTED,false));
        if(active)ui.add(row,ui.label(" ✓",20,GREEN,true),WRAP,WRAP,0);
        if(!allowed || !idle || active) {
            if(!allowed)ui.enabled(row,false);
            return;
        }
        ui.clickable(row,0,12,()->{
            settings.dismiss();
            if(project!=null&&!id.equals("full")) {select(id,name);return;}
            settings=new AlertDialog.Builder(ui).setTitle("Use "+name+"?")
                .setMessage((details.isEmpty()?"":details+"\n\n")+(project==null?"Apply to this chat only?":"Apply to the new chat only?"))
                .setNegativeButton("Cancel",null)
                .setPositiveButton("Apply",(d,w)->{
                    if(project!=null)select(id,name);
                    else request("setMode",id,revision);
                }).show();
        });
    }
}
