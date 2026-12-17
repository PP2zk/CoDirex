package dev.direct.codex;

import android.app.AlertDialog;
import android.graphics.Typeface;
import android.view.*;
import android.widget.*;
import org.json.*;
import java.util.concurrent.Executor;
import static dev.direct.codex.Ui.*;

final class TurnDiff {
    static void addPill(Ui ui,LinearLayout parent,JSONObject changes,Pc host,String id,String turn,Executor network,int topGapDp) {
        if (changes==null || turn.isEmpty()) return;
        int count=changes.optInt("count");
        LinearLayout row=ui.box(true);
        ui.padding(row,14,9);
        ui.add(row,ui.label(count==0?"Diff unavailable":count+(count==1?" file changed":" files changed"),14,TEXT,true),WRAP,WRAP,1);
        counts(ui,row,changes);
        row.addView(ui.label("   ›",16,MUTED,true));
        ui.clickable(row,FAINT,22,()->{
            if (count==0) {
                Toast.makeText(ui,changes.optString("note"),Toast.LENGTH_LONG).show();
                return;
            }
            LinearLayout panel=ui.box(false);
            ui.padding(panel,16,8);
            TextView status=ui.fill(panel,ui.label("Loading changes…",14,MUTED,false));
            AlertDialog dialog=new AlertDialog.Builder(ui).setTitle("Files changed").setView(panel)
                .setPositiveButton("Close",null).show();
            network.execute(()->{
                try {
                    JSONObject result=host.post("/diff",new JSONObject().put("id",id).put("turnId",turn));
                    JSONArray files=result.getJSONArray("files");
                    ui.runOnUiThread(()->{
                        if (!dialog.isShowing()) return;
                        String note=result.optString("note");
                        status.setText(note);
                        if (note.isEmpty()) status.setVisibility(View.GONE);
                        ExpandableListView list=ui.fill(panel,new ExpandableListView(ui));
                        list.setGroupIndicator(null);
                        list.setAdapter(new Files(ui,files));
                        if (files.length()==1) list.expandGroup(0);
                    });
                } catch (Exception e) {
                    ui.runOnUiThread(()->{if (dialog.isShowing()) status.setText("Could not load changes. Reopen this diff or check your computer.");});
                }
            });
        });
        ui.gap(parent,topGapDp);
        ui.add(parent,row,WRAP,WRAP,0).setMinimumHeight(ui.dp(44));
        ((LinearLayout.LayoutParams)row.getLayoutParams()).gravity=Gravity.CENTER_HORIZONTAL;
        ui.gap(parent,6);
    }

    private static void counts(Ui ui,LinearLayout row,JSONObject f) {
        if (!f.optBoolean("known",f.has("added"))) return;
        row.addView(ui.label("   +"+f.optInt("added"),13,GREEN,true));
        row.addView(ui.label("   −"+f.optInt("removed"),13,RED,true));
    }

    private static final class Files extends BaseExpandableListAdapter {
        final Ui ui;
        final JSONArray files;
        final String[][] lines;
        Files(Ui ui,JSONArray files) {
            this.ui=ui;
            this.files=files;
            lines=new String[files.length()][];
        }
        public int getGroupCount(){return files.length();}
        public JSONObject getGroup(int g){return files.optJSONObject(g);}
        public long getGroupId(int g){return g;}
        public long getChildId(int g,int c){return c;}
        public boolean hasStableIds(){return false;}
        public boolean isChildSelectable(int g,int c){return false;}
        public int getChildrenCount(int g){
            if (lines[g]==null) lines[g]=getGroup(g).optString("text").split("\n");
            return lines[g].length;
        }
        public String getChild(int g,int c){return lines[g][c];}
        public View getGroupView(int g,boolean expanded,View old,ViewGroup parent){
            LinearLayout row=ui.box(true);
            ui.padding(row,4,12);
            JSONObject f=getGroup(g);
            ui.flex(row,ui.label((expanded?"⌄  ":"›  ")+f.optString("path"),14,TEXT,true));
            counts(ui,row,f);
            return row;
        }
        public View getChildView(int g,int c,boolean last,View old,ViewGroup parent){
            String line=getChild(g,c);
            TextView v=old instanceof TextView t?t:ui.label("",12,TEXT,false);
            ui.padding(v,4,2);
            v.setTypeface(Typeface.MONOSPACE);
            v.setText(line);
            boolean plus=line.startsWith("+"),minus=line.startsWith("-");
            v.setTextColor(plus?GREEN:minus?RED:line.startsWith("@@")?MUTED:TEXT);
            v.setBackgroundColor(plus?PALE:minus?0xffffeae8:BG);
            return v;
        }
    }
}
