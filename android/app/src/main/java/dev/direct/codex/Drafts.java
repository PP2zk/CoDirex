package dev.direct.codex;

import java.util.*;

// Only strings survive Activity replacement. Inner maps belong to the UI thread.
final class Drafts {
    private static final Map<String,Map<String,String>> computers=new HashMap<>();

    static synchronized Map<String,String> forComputer(Pc host) {
        if (host==null) return new HashMap<>();
        return computers.computeIfAbsent(Alerts.key(host),key->new HashMap<>());
    }

    static synchronized void retain(List<Pc> hosts) {
        Set<String> valid=new HashSet<>();
        for (Pc host:hosts) valid.add(Alerts.key(host));
        computers.keySet().retainAll(valid);
    }
}
