package dev.direct.codex;

import java.util.List;
import org.json.JSONArray;
import org.json.JSONObject;

final class ChatState {
    // A refresh may omit the prediction while the renderer is mounting.
    static String suggestion(String previousHead,String previous,JSONObject page) {
        String head=page.optString("headId");
        if (head.isEmpty()) return "";
        String next=page.optString("suggestion","");
        if (!next.trim().isEmpty()) return next;
        return head.equals(previousHead)?previous:"";
    }

    static String attachmentNotice(boolean supportsFiles,boolean online,boolean loading) {
        if (supportsFiles) return null;
        if (online) return "File attachments are unavailable for this chat.";
        return loading ? "Chat is still loading. Try attaching files once it opens."
                       : "Reconnect to this chat before attaching files.";
    }

    static String status(String value) {
        return switch(value) {
            case "active" -> "Working";
            case "waitingOnApproval" -> "Needs approval";
            case "bothPending" -> "Needs approval and input";
            case "waitingOnUserInput" -> "Needs input";
            case "systemError" -> "Error";
            case "notLoaded", "idle" -> "Idle";
            default -> "Unknown";
        };
    }
    static boolean pending(String mode) {
        return "waitingOnApproval".equals(mode) || "waitingOnUserInput".equals(mode) || "bothPending".equals(mode);
    }

    static String mode(JSONObject page) {
        String mode=page.optString("status");
        JSONArray flags=page.optJSONArray("activeFlags");
        if (flags==null || !(pending(mode) || "active".equals(mode))) return mode;
        boolean approval=false, input=false;
        for (int i=0;i<flags.length();i++) {
            approval |= "waitingOnApproval".equals(flags.optString(i));
            input |= "waitingOnUserInput".equals(flags.optString(i));
        }
        if (approval && input) return "bothPending";
        if (approval) return "waitingOnApproval";
        return input?"waitingOnUserInput":mode;
    }

    static boolean failed(JSONObject row) {
        return row.optBoolean("toolFailed") || switch(row.optString("toolStatus")) {
            case "failed","interrupted","declined","cancelled","canceled","error","denied","aborted","timedOut" -> true;
            default -> false;
        };
    }

    static boolean sameGroup(JSONObject first,JSONObject next) {
        return next!=null && "tool".equals(next.optString("role"))
            && first.optString("sourceTurn").equals(next.optString("sourceTurn"))
            && first.optString("activityGroup").equals(next.optString("activityGroup"));
    }

    record Activity(String focus,boolean paused,boolean compacting,boolean footer) {
        static final Activity NONE=new Activity("",false,false,false);
        boolean owns(JSONObject row) {
            return !focus.isEmpty() && focus.equals(row.optString("id"));
        }
        boolean ownsGroup(JSONObject first,List<JSONObject> batch) {
            if (batch==null) return owns(first);
            for (JSONObject child:batch) if (owns(child)) return true;
            return false;
        }
        boolean running(JSONObject row) {
            return !paused && owns(row) && row.optString("activityGroup").isEmpty();
        }
    }

    static Activity activity(JSONObject page) {
        String turn=page.optString("turnId"), mode=mode(page);
        boolean paused=pending(mode);
        if (turn.isEmpty() || (!paused && !"active".equals(mode))) return Activity.NONE;
        if (page.optBoolean("compacting")) return paused?Activity.NONE:new Activity("",false,true,true);
        JSONArray items=page.optJSONArray("messages");
        int end=items==null?-1:items.length()-1;
        JSONObject tail=end<0?null:items.optJSONObject(end);
        if (tail!=null && tail.optBoolean("streaming")) return Activity.NONE;
        String focus=activeTool(turn,items);
        // Keep the last labelled phase between calls until a new message arrives.
        while (tail!=null && "media".equals(tail.optString("role")) && turn.equals(tail.optString("sourceTurn")))
            tail=items.optJSONObject(--end);
        if (focus.isEmpty() && tail!=null && turn.equals(tail.optString("sourceTurn"))
                && !tail.optBoolean("browserComplete") && "tool".equals(tail.optString("role")) && !tail.optString("activityGroup").isEmpty()) {
            focus=tail.optString("id");
        }
        return new Activity(focus,paused,false,!paused && focus.isEmpty());
    }

    static String activeTool(String turn,JSONArray messages) {
        for (int i=messages==null?-1:messages.length()-1;i>=0;i--) {
            JSONObject m=messages.optJSONObject(i);
            if (m!=null && turn.equals(m.optString("sourceTurn")) && "tool".equals(m.optString("role"))
                && !m.optBoolean("browserComplete") && !failed(m) && "inProgress".equals(m.optString("toolStatus"))) return m.optString("id");
        }
        return "";
    }

    static String toolLabel(JSONObject tool) {
        String status=tool.optString("toolStatus");
        return tool.optString("text")+(status.isEmpty()?"":" · "+status);
    }

    static String runningLabel(JSONObject tool) {
        return "Running "+tool.optString("text");
    }
}
