package dev.direct.codex;

import android.app.AlertDialog;
import android.text.SpannableString;
import android.text.Spanned;
import android.text.style.ImageSpan;
import android.view.Gravity;
import android.widget.*;
import java.util.*;
import java.util.function.Consumer;
import org.json.*;

final class ModelPicker {
    record Choice(String model,String name,String effort,String speed,String tier) {
        String summary() {
            return name+(effort.isEmpty()?"":" · "+title(effort));
        }
        boolean fast() {
            return "fast".equalsIgnoreCase(speed) || "priority".equalsIgnoreCase(speed) || "Fast".equalsIgnoreCase(tier);
        }
        JSONObject payload() throws JSONException {
            return new JSONObject().put("model",model).put("effort",effort).put("speed",speed);
        }
    }

    static Choice desktop(JSONObject settings) {
        if (settings==null) return null;
        String model=settings.optString("model","");
        if (model.isEmpty()) return null;
        String name=model;
        if (model.startsWith("gpt-")) {
            String[] parts=model.substring(4).split("-");
            for (int i=0;i<parts.length;i++) parts[i]=title(parts[i]);
            name="GPT-"+String.join(" ",parts);
        }
        return new Choice(model,name,settings.optString("effort",""),settings.optString("speed",""),"");
    }

    static void render(TextView button, Choice choice) {
        boolean fast=choice!=null && choice.fast();
        String label=choice==null?"Model":choice.summary();
        SpannableString text=new SpannableString(label+(fast?" \uFFFC":"")+"  ›");
        if (fast) {
            int start=label.length()+1;
            text.setSpan(new ImageSpan(button.getContext(),R.drawable.fast,ImageSpan.ALIGN_BOTTOM),
                start,start+1,Spanned.SPAN_EXCLUSIVE_EXCLUSIVE);
        }
        button.setText(text);
        button.setContentDescription(fast?label+", Fast":label);
    }

    private final Ui ui;
    private final JSONArray models;
    private final Consumer<Choice> save;
    private final TextView model,reasoning,speed,details;
    private AlertDialog dialog;
    private JSONObject selected;

    static JSONObject match(JSONArray models,String active) {
        for (int i=0;i<models.length();i++) {
            JSONObject v=models.optJSONObject(i);
            if (v!=null && (active.isEmpty()?v.optBoolean("isDefault"):
                active.equals(v.optString("model")) || active.equals(v.optString("id")))) return v;
        }
        return null;
    }

    static Choice display(Choice choice,JSONArray models) {
        if (choice==null || models==null) return choice;
        JSONObject v=match(models,choice.model());
        String name=v==null?"Custom":v.optString("name",choice.name());
        return new Choice(choice.model(),name,choice.effort(),choice.speed(),choice.tier());
    }
    private String effort;
    private JSONObject tier;

    static String title(String value) {
        if (value.isEmpty()) return value;
        return Character.toUpperCase(value.charAt(0))+value.substring(1);
    }

    ModelPicker(Ui ui,JSONObject catalog,Choice current,Consumer<Choice> save) throws JSONException {
        this.ui=ui;
        this.save=save;
        models=catalog.getJSONArray("models");
        LinearLayout content=ui.box(false);
        ui.padding(content,20,12);
        model=row(content,"Model",this::chooseModel);
        reasoning=row(content,"Reasoning effort",this::chooseEffort);
        speed=row(content,"Speed",this::chooseSpeed);
        details=ui.fill(content,ui.label("",13,Ui.MUTED,false));
        ui.padding(details,4,6);
        TextView scope=ui.fill(content,ui.label(
            catalog.optBoolean("applySelection") ? (catalog.optBoolean("newDraft") ?
                "Apply saves the model and reasoning effort as defaults for new chats." :
                "Changing models also saves the model and effort for new chats. Changing only the effort affects this chat.") :
            "Applies to Send, Resume and edits in this chat. Codex remembers the model and effort. Select Use desktop to follow the chat’s current settings. Queue and Steer always use desktop settings.",13,Ui.MUTED,false));
        ui.padding(scope,4,6);
        String active=current==null?catalog.optString("current"):current.model();
        JSONObject first=match(models,active);
        if(first==null) {
            model.setText((active.isEmpty()?"Unavailable":"Custom")+(models.length()==0?"":"  ›"));
            reasoning.setText(current==null || current.effort().isEmpty()?"Unavailable":title(current.effort()));
            speed.setText(current==null || current.speed().isEmpty()?"Unavailable":current.fast()?"Fast":title(current.speed()));
            details.setText((active.isEmpty()?"":active+"\n")+(models.length()==0?
                "No selectable models for this provider. Use desktop to keep the current settings.":
                "Choose a listed model to change settings."));
        } else select(first);
        if(current!=null && first!=null) {
            JSONArray efforts=first.getJSONArray("efforts"), tiers=first.getJSONArray("speeds");
            for(int i=0;i<efforts.length();i++) if(current.effort().equals(efforts.optString(i))) effort=current.effort();
            for(int i=0;i<tiers.length();i++) {
                JSONObject option=tiers.getJSONObject(i);
                if(current.speed().equals(option.getString("id")) || (current.fast() && "Fast".equalsIgnoreCase(option.optString("name")))) tier=option;
            }
            refresh();
        }
        ScrollView scroll=new ScrollView(ui);
        scroll.addView(content);
        dialog=new AlertDialog.Builder(ui).setTitle("Turn settings").setView(scroll)
            .setNeutralButton("Use desktop",(d,w)->save.accept(null))
            .setNegativeButton("Cancel",null)
            .setPositiveButton("Apply",(d,w)->save.accept(new Choice(selected.optString("model"),
                selected.optString("name"),effort,tier.optString("id"),tier.optString("name")))).show();
        dialog.getButton(AlertDialog.BUTTON_POSITIVE).setEnabled(selected!=null);
    }

    private TextView row(LinearLayout parent,String label,Runnable action) {
        LinearLayout line=ui.fill(parent,ui.box(true));
        ui.padding(line,4,8);
        line.setMinimumHeight(ui.dp(52));
        ui.add(line,ui.label(label,14,Ui.TEXT,true),Ui.WRAP,Ui.WRAP,0);
        ui.gap(line,8);
        TextView value=ui.flex(line,ui.label("",14,Ui.GREEN,true));
        value.setGravity(Gravity.END);
        ui.clickable(line,Ui.WHITE,12,action);
        ui.line(parent);
        return value;
    }

    private void select(JSONObject value) {
        selected=value;
        if(dialog!=null) dialog.getButton(AlertDialog.BUTTON_POSITIVE).setEnabled(true);
        JSONArray values=value.optJSONArray("efforts");
        effort=values.optString(0,"");
        for(int i=0;i<values.length();i++) if(values.optString(i).equals(value.optString("defaultEffort"))) effort=values.optString(i);
        tier=value.optJSONArray("speeds").optJSONObject(0);
        refresh();
    }

    private void refresh() {
        model.setText(selected.optString("name")+"  ›");
        reasoning.setText(effort.isEmpty()?"Unavailable":title(effort)+"  ›");
        speed.setText(tier.optString("name")+"  ›");
        details.setText(selected.optJSONArray("speeds").length()==1?
            "This model offers standard speed only.":tier.optString("description",""));
        details.setVisibility(details.length()==0?android.view.View.GONE:android.view.View.VISIBLE);
    }

    private void chooseModel() { if(models.length()==0) return; choose("Model",models,selected==null?"":selected.optString("model"),"model",i->select(models.optJSONObject(i))); }
    private void chooseEffort() {
        if(selected==null) { chooseModel();return; }
        if(effort.isEmpty()) { ui.toast("No reasoning options for this model.");return; }
        JSONArray a=selected.optJSONArray("efforts");
        choose("Reasoning effort",a,effort,"",i->{ effort=a.optString(i);refresh(); });
    }
    private void chooseSpeed() {
        if(selected==null) { chooseModel();return; }
        JSONArray a=selected.optJSONArray("speeds");
        choose("Speed",a,tier.optString("id"),"id",i->{tier=a.optJSONObject(i);refresh();});
    }
    private void choose(String caption,JSONArray array,String active,String key,Consumer<Integer> select) {
        String[] labels=new String[array.length()];
        int checked=-1;
        for(int i=0;i<array.length();i++) {
            JSONObject v=array.optJSONObject(i);
            labels[i]=v==null?title(array.optString(i)):v.optString("name");
            if(active.equals(v==null?array.optString(i):v.optString(key))) checked=i;
        }
        new AlertDialog.Builder(ui).setTitle(caption).setSingleChoiceItems(labels,checked,(d,i)->{
            d.dismiss();
            select.accept(i);
        }).setNegativeButton("Cancel",null).show();
    }
}
