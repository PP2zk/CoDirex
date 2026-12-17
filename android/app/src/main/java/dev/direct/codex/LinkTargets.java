package dev.direct.codex;

import java.util.regex.Matcher;
import java.util.regex.Pattern;

/** Identify candidate destinations only. Authorization and path resolution belong to the PC. */
final class LinkTargets {
    private static final Pattern START=Pattern.compile("(?i)(?<![a-z0-9_:/])(?:https?://|file:/+|/?[a-z]:[/\\\\])");
    private static final Pattern WEB=Pattern.compile("(?i)^https?://[^/?#\\s\\\\]+(?:[/?#][^\\s\\\\]*)?$");
    private static final Pattern DRIVE=Pattern.compile("(?i)^(?:file:/+|/?[a-z]:[/\\\\]).+");
    private static final Pattern EXTENSION=Pattern.compile("\\.[\\p{L}0-9_+-]{1,16}(?:(?::\\d+){1,2}|#L?\\d+(?:-L?\\d+)?)?$");
    private static final Pattern SCHEME=Pattern.compile("^[a-zA-Z][a-zA-Z0-9+.-]*:");

    static boolean supported(String target) {
        if (target.isEmpty() || target.startsWith("#") || target.startsWith("//") ||
            target.startsWith("\\\\") || !target.equals(target.trim())) return false;
        for(int i=0;i<target.length();i++) if (Character.isISOControl(target.charAt(i))) return false;
        if (WEB.matcher(target).matches() || DRIVE.matcher(target).matches()) return true;
        // A Markdown destination may be relative to a known project root.
        return !SCHEME.matcher(target).find() && !target.startsWith("/") && !target.startsWith("\\");
    }

    interface Found {void add(int start,int end,String target);}

    static void scan(String text,Found found) {
        Matcher starts=START.matcher(text);
        int cursor=0;
        while (starts.find(cursor)) {
            int start=starts.start(), i=starts.end(), depth=0, firstSpace=-1, fileEnd=-1;
            boolean web=text.regionMatches(true,start,"http",0,4);
            char before=start>0?text.charAt(start-1):0;
            char quote=before=='"' || before=='\''?before:before=='“'?'”':before=='‘'?'’':0;
            for (;i<text.length();i++) {
                char c=text.charAt(i);
                if (Character.isISOControl(c) || c==quote || "<>\"“”‘’".indexOf(c)>=0) break;
                if (quote==0 && "，。；！？、）】」》".indexOf(c)>=0) break;
                if (quote==0 && firstSpace>=0 && (c=='/' || c=='\\') &&
                    (Character.isWhitespace(text.charAt(i-1)) || (i+1<text.length() && Character.isWhitespace(text.charAt(i+1))))) break;
                if (quote==0 && c=='(') {
                    if (firstSpace>=0 && START.matcher(text).region(i+1,text.length()).lookingAt()) break;
                    depth++;
                }
                if (quote==0 && c==')' && depth--==0) break;
                // A dotted segment before a space may still be a directory.
                // Only infer a filename boundary after the last path separator.
                if (c=='/' || c=='\\') firstSpace=fileEnd=-1;
                if (Character.isWhitespace(c)) {
                    if (web) break;
                    if (quote==0 && before!='(' && before!='<') {
                        if (firstSpace<0) firstSpace=i;
                        if (i+1<text.length() && START.matcher(text).region(i+1,text.length()).lookingAt()) break;
                        if (fileEnd<0 && EXTENSION.matcher(text).region(Math.max(start,i-40),i).find()) fileEnd=i;
                    }
                }
            }
            int end=i;
            if (quote==0) while(end>starts.end() && ".,;:!?]} ".indexOf(text.charAt(end-1))>=0) end--;
            if (fileEnd>=0) end=Math.min(end,fileEnd);
            else if (firstSpace>=0 && firstSpace<end && !EXTENSION.matcher(text).region(Math.max(start,end-40),end).find())
                end=firstSpace;
            if (end>starts.end()) {
                String target=text.substring(start,end);
                if (supported(target)) found.add(start,end,target);
            }
            cursor=Math.max(starts.end(),end);
        }
    }
}
