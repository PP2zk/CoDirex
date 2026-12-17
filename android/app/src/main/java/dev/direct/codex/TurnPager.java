package dev.direct.codex;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import org.json.JSONArray;
import org.json.JSONObject;

/** UI-thread state. A page is one whole turn, even if it has no visible items. */
final class TurnPager {
    private final ArrayList<JSONObject> pages = new ArrayList<>(); // newest first
    private int contiguous;
    int remaining;
    String cursor = "";
    boolean manual, failed;

    private static String id(JSONObject p) { return p.optString("sliceId"); }
    private static String next(JSONObject p) { return p.isNull("nextCursor") ? "" : p.optString("nextCursor"); }

    boolean latest(JSONObject page, boolean reset) {
        if (reset || id(page).isEmpty()) pages.clear();
        if (!pages.isEmpty() && id(pages.get(0)).equals(id(page))) {
            pages.set(0,page);
            return false;
        }
        // A desktop revert may put an already visible turn back at the head.
        int index = indexOf(page);
        if (index>=0) pages.subList(0,index+1).clear();
        pages.add(0,page);
        contiguous=1;
        cursor=next(page);
        remaining=4;
        manual=failed=false;
        if (cursor.isEmpty()) finish();
        return true;
    }

    // Cumulative text replaces the same item. Never mutate a page already on screen.
    static JSONObject partial(JSONObject page,JSONObject frame) throws org.json.JSONException {
        String turn=frame.optString("turn");
        if (page==null || turn.isEmpty() || !turn.equals(page.optString("headId"))) return null;
        // A final snapshot wins even over a longer delta delayed by transport.
        if (page.has("sliceStatus") && !"inProgress".equals(page.optString("sliceStatus"))) return null;
        JSONObject item=frame.getJSONObject("partial");
        if (!item.optBoolean("streaming")) return null;
        String key=item.getString("id");
        JSONArray old=page.getJSONArray("messages"), items=new JSONArray();
        boolean replaced=false;
        for (int i=0;i<old.length();i++) {
            JSONObject row=old.getJSONObject(i);
            if (row.optBoolean("finalReply") && turn.equals(row.optString("sourceTurn"))) return null;
            if (key.equals(row.optString("id"))) {
                if (!row.optBoolean("streaming")) return null;
                row=item;
                replaced=true;
            }
            items.put(row);
        }
        if (!replaced) items.put(item);
        JSONObject copy=new JSONObject();
        for (java.util.Iterator<String> it=page.keys();it.hasNext();) {
            String name=it.next();
            copy.put(name,page.get(name));
        }
        return copy.put("messages",items);
    }

    void pull() {
        if (!failed) remaining=10;
        manual=true;
        failed=false;
    }

    private int indexOf(JSONObject page) {
        for (int i=0;i<pages.size();i++) if (id(pages.get(i)).equals(id(page))) return i;
        return -1;
    }

    boolean append(JSONObject page) {
        if (id(page).isEmpty()) {
            if (!next(page).isEmpty()) return false;
            finish();
            return true;
        }
        int index=indexOf(page);
        if ((index>=0 && index<contiguous) || cursor.equals(next(page))) return false;
        if (index>=contiguous) {
            // Replace the former live turn with its final version before reusing older pages.
            pages.subList(contiguous,index+1).clear();
        }
        pages.add(contiguous++,page);
        remaining--;
        cursor=next(page);
        if (cursor.isEmpty()) finish();
        else if (index>=0) {
            remaining=Math.max(0,remaining-(pages.size()-contiguous));
            contiguous=pages.size();
            cursor=next(pages.get(contiguous-1));
            if (cursor.isEmpty()) finish();
        }
        return true;
    }

    private void finish() {
        pages.subList(contiguous,pages.size()).clear();
        remaining=0;
        cursor="";
    }

    // Native Resume creates a fresh ID without an opening user message.
    // Only bridge adjacent interrupted pages, never a gap during reconciliation.
    LinkedHashMap<String,String> activityOwners() {
        LinkedHashMap<String,String> owners=new LinkedHashMap<>();
        String owner="";
        for (int i=0;i<pages.size();i++) {
            JSONObject page=pages.get(i);
            String status=page.optString("sliceStatus");
            if (i==contiguous || !"interrupted".equals(status)) owner="";
            if ("completed".equals(status)) owner=id(page);
            if (owner.isEmpty()) continue;
            if (!owner.equals(id(page))) owners.put(id(page),owner);
            JSONArray items=page.optJSONArray("messages");
            JSONObject first=items==null?null:items.optJSONObject(0);
            // A hidden opening prompt and a later visible steer are both possible.
            // Older companions expose only the projected rows.
            boolean visiblePrompt=first!=null && "user".equals(first.optString("role"));
            if (page.optBoolean("opensWithUser",visiblePrompt)) owner="";
        }
        return owners;
    }

    void collect(LinkedHashMap<String,JSONObject> messages) {
        for (int i=pages.size()-1;i>=0;i--) {
            JSONArray items=pages.get(i).optJSONArray("messages");
            for (int j=0;items!=null && j<items.length();j++) {
                JSONObject item=items.optJSONObject(j);
                if (item!=null) messages.put(item.optString("id"),item);
            }
        }
    }
}
