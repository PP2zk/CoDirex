package dev.direct.codex;

import java.util.*;
import org.json.JSONObject;

/** Project the visible timeline without touching the original pages or message IDs. */
final class TurnActivity {
    // Group the raw activity before filtering. Commands and progress text
    // between views stay in place. A user bubble or new turn starts a strip.
    static List<JSONObject> galleries(List<JSONObject> history,Map<JSONObject,List<JSONObject>> strips) {
        strips.clear();
        List<JSONObject> rows=new ArrayList<>();
        String turn="";
        List<JSONObject> strip=null;
        for (JSONObject row:history) {
            String role=row.optString("role"), source=row.optString("sourceTurn");
            if (!source.equals(turn) || "user".equals(role)) strip=null;
            turn=source;
            if ("media".equals(role)) {
                if (strip!=null) {strip.add(row); continue;}
                strip=new ArrayList<>();
                strip.add(row);
                strips.put(row,strip);
            }
            rows.add(row);
        }
        return rows;
    }

    static String visibleTurn(JSONObject row, Map<String,String> owners) {
        String turn=row.optString("sourceTurn");
        return owners.getOrDefault(turn,turn);
    }

    static List<JSONObject> visible(List<JSONObject> history, Set<String> open) {
        return visible(history,open,Collections.emptyMap());
    }

    static List<JSONObject> visible(List<JSONObject> history, Set<String> open, Map<String,String> owners) {
        Set<String> completed=new HashSet<>();
        for (JSONObject row:history) {
            String turn=row.optString("sourceTurn");
            if (!turn.isEmpty() && "assistant".equals(row.optString("role")) && row.optBoolean("finalReply"))
                completed.add(turn);
        }
        if (completed.isEmpty()) return history;
        List<JSONObject> visible=new ArrayList<>();
        Set<String> headers=new HashSet<>();
        for (JSONObject row:history) {
            String turn=visibleTurn(row,owners), role=row.optString("role");
            if (completed.contains(turn) && !row.optBoolean("finalReply") &&
                ("assistant".equals(role) || "tool".equals(role) || "media".equals(role))) {
                if (headers.add(turn)) {
                    Map<String,String> header=new HashMap<>();
                    header.put("role","activity");
                    header.put("sourceTurn",turn);
                    visible.add(new JSONObject(header));
                }
                if (!open.contains(turn)) continue;
            }
            visible.add(row);
        }
        return visible;
    }
}
