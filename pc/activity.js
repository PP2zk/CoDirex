function desktopActivities([id, turn, previous, mode, hint], runtime, report) {
    if (location.origin !== "app://-" || window !== window.top) return "";
    const root = document.getElementById("root");
    if (!root) return "";
    const key = Object.keys(root).find(k => k.startsWith("__reactContainer$"));
    const cacheKey = ["local", id, turn].join("\0");
    const baseKey = name => name.replace(/^(mixed|refined):/, "");
    function schema(name, value) {
        if (typeof name !== "string") return "unknown";
        if (value === "pending" || value === null) return "";
        const valid = h => h?.id === "local:" + baseKey(name) &&
            typeof h.summary === "string" && typeof h.past === "string";
        if (!name.startsWith("mixed:") && typeof value?.context === "string" &&
            Array.isArray(value.tools) && value.tools.every(t => typeof t === "string") &&
            (value.heading === null || valid(value.heading))) return "structured";
        if (!name.startsWith("refined:") && valid(value) && !("heading" in value)) return "flat";
        return "unknown";
    }
    function compatible(map, format) {
        if (!(map instanceof Map)) return false;
        for (const [name, v] of map) {
            const shape = schema(name,v);
            if (shape && shape !== format) return false;
        }
        return true;
    }
    // Require a positive native example in one unambiguous signal family.
    // Empty maps and reservations carry no information about the writer.
    function identify(scope) {
        let family, format, pending = false, incompatible = false;
        for (const [kind, bindings] of scope.familyBindings) {
            if (kind.kind !== "signal-family") continue;
            let found, invalid = false, unknown = false;
            for (const [k, binding] of bindings) {
                if (typeof k !== "string" || !/^local\0[0-9a-f-]{36}\0[0-9a-f-]{36}$/i.test(k)) continue;
                const map = binding.value.get();
                if (!(map instanceof Map)) { invalid = true; continue; }
                for (const [name, v] of map) {
                    if (v === "pending") pending = true;
                    const shape = schema(name,v);
                    if (!shape) continue;
                    if (shape === "unknown" || (found && found !== shape)) invalid = unknown = true;
                    else found = shape;
                }
            }
            if (!found) {
                // Other families can use the same turn key for unrelated non-map data.
                incompatible ||= unknown;
                continue;
            }
            if (invalid) return {reason:"activity-incompatible"};
            if (family) return {reason:"activity-ambiguous"};
            family = kind;
            format = found;
        }
        if (family) return {family, format};
        return {reason:incompatible ? "activity-incompatible" : pending ? "activity-pending" : "activity-empty"};
    }
    function readFamily(scope, cached) {
        if (!(scope?.familyBindings instanceof Map)) return;
        for (const bindings of scope.familyBindings.values()) {
            const entry = bindings instanceof Map && bindings.get(cacheKey);
            if (!entry || entry.cacheKey !== cacheKey || typeof entry.value?.get !== "function") continue;
            let phases;
            try { phases = entry.value.get(); } catch { continue; }
            if (!(phases instanceof Map)) continue;
            for (const [name, value] of phases) {
                const shape = schema(name,value);
                const phase = shape === "structured" ? value.heading : shape === "flat" ? value : null;
                if (!phase) continue;
                const call = baseKey(name);
                if (name !== call || !cached.has(call)) cached.set(call, phase);
            }
        }
    }
    // Only extract the two desktop captions and their tool identities.
    let foreground = false, background, router;
    function snapshot() {
        const current = root[key]?.stateNode?.current;
        if (!current) return "";
        const pending = [[current, false]], expected = "/local/" + id, labels = new Map();
        let routed = false, routeChecked = false, navigating = false;
        const cached = new Map(), scopes = new Set();
        function collect(item, phase, grouped = false) {
            if (!phase || (item.turnId && item.turnId !== turn) || (item.threadId && item.threadId !== id)) return;
            const call = item.commandExecutionItemId ?? item.callId ?? item.sourceItemId;
            const {id: group, summary, past} = phase;
            if (![call, group, summary, past].every(s => typeof s === "string" && s.trim() && s.length <= 256 && !/[\r\n]/.test(s))) return;
            if (grouped || !labels.has(call)) labels.set(call, {group, summary, past});
        }
        function collectProjected(node) {
            // Collapsed groups may only have the projected turn items in React's memo cache.
            for (const memo of node.updateQueue?.memoCache?.data ?? []) {
                if (!Array.isArray(memo)) continue;
                for (const items of memo) if (Array.isArray(items) && items.length && items[0]?.type) {
                    for (const item of items) if (item?.activityPhase) collect(item, item.activityPhase);
                }
            }
        }
        while (pending.length) {
            const [node, parentHidden] = pending.pop();
            if (node.sibling) pending.push([node.sibling, parentHidden]);
            const hidden = parentHidden || (node.tag === 22 && node.memoizedState != null);
            if (node.child) pending.push([node.child, hidden]);
            const p = node.memoizedProps, route = p?.router?.state;
            if (!hidden && !routeChecked && typeof route?.location?.pathname === "string") {
                routeChecked = true;
                router = p.router;
                const dest = route.navigation?.location?.pathname;
                navigating = !!dest;
                routed = route.location.pathname === expected && (!dest || dest === expected);
            }
            // Scope providers outlive the transcript. A different foreground
            // route never grants access to its own projected rows or status.
            if (p?.value instanceof Map && node.type?.$$typeof === Symbol.for("react.context")) {
                for (const scope of p.value.values()) if (scope?.familyBindings) scopes.add(scope);
            }
            if (hidden || !routed) {
                if (p?.hostId === "local" && p.conversationId === id && p.turnId === turn) {
                    collectProjected(node);
                }
                continue;
            }
            if ((p?.conversationId && p.conversationId !== id) || (p?.turnId && p.turnId !== turn)) continue;
            const units = p?.unit ? [p.unit] : p?.units;
            if (Array.isArray(units)) for (const u of units) {
                if (u?.kind !== "group" || !Array.isArray(u.items)) continue;
                for (const {item} of u.items) if (item) collect(item, u.phase ?? item.activityPhase, true);
            }
            collectProjected(node);
        }
        foreground = routed;
        background = !navigating && routeChecked && !routed && mode === "background" ? scopes : null;
        for (const scope of scopes) readFamily(scope, cached);
        for (const [call, phase] of cached) {
            if (labels.has(call) && routed) continue;
            if (!routed) labels.delete(call);
            collect({callId:call}, phase);
            if (labels.has(call)) labels.get(call).cached = true;
        }
        if (!routed) for (const value of labels.values()) value.cached = true;
        const rows = [...labels].slice(-128);
        return routed || rows.length ? JSON.stringify(Object.fromEntries(rows)) : "";
    }
    // Newest-turn identity and grouping come from the phone's live snapshot.
    // The offscreen renderer may no longer have a manager, history or projection.
    async function generate(scopes) {
        try {
            const load = await runtime();
            if (!load) return snapshot();
            if (router?.state?.navigation?.location || router?.state?.location?.pathname === "/local/"+id) return snapshot();
            const service = load("GaA7").appServices?.activityLabels;
            if (typeof service?.generateActivityLabel !== "function") { report("activity-service"); return snapshot(); }
            const scope = [...scopes].find(s => s.token === load("OWtl").u);
            if (!scope) return snapshot();
            const client = scope.signalBindings.get(load("OMIV").M)?.get();
            if (!client?.getFeatureGate("1841011073", {disableExposureLog:true})?.value) return snapshot();
            for (const [kind, bindings] of scope.familyBindings) {
                if (kind.kind !== "signal-family") continue;
                const local = bindings.get("local")?.value?.get();
                if (typeof local?.getConversation === "function") {
                    const chat = local.getConversation(id);
                    const history = chat?.turnHistory;
                    const latest = history?.islands.at(-1)?.entries.at(-1)?.value;
                    const current = history?.entitiesByKey[latest] ?? chat?.turns?.at(-1);
                    if (chat?.isReadOnly || chat?.requests?.length ||
                        (current?.turnId === turn && (current.status !== "inProgress" ||
                         current.safetyBuffering?.showBufferingUi || current.isSafetyBlocked ||
                         current.isReadOnly || load("Biv6").Z(current)))) return snapshot();
                }
            }
            let signal, format, saved = new Map();
            try {
                const match = identify(scope);
                if (!match.family) report(match.reason);
                else {
                    const target = match.family.resolve(scope,new Map([[scope.token.id,scope]]),cacheKey);
                    const map = target.get();
                    if (compatible(map,match.format)) {
                        signal = target;
                        format = match.format;
                        saved = map;
                    } else report("activity-incompatible");
                }
            } catch { report("activity-read"); }
            // Keep reservations across native cache eviction, scoped to this
            // renderer and account. Only share a signal when Desktop owns it.
            const slot = Symbol.for("codirex.activity.requests");
            const store = window[slot] ??= new WeakMap();
            if (!store.has(client)) store.set(client,new Map());
            const turns = store.get(client);
            if (!turns.has(cacheKey)) {
                if (turns.size >= 64) turns.delete(turns.keys().next().value);
                turns.set(cacheKey,new Map());
            }
            const requests = turns.get(cacheKey);
            const key = hint.Key;
            if (!signal) {
                const existing = snapshot();
                const rows = JSON.parse(existing || "{}");
                if (Object.hasOwn(rows,key) || Object.hasOwn(rows,key+":0")) return existing;
            }
            if (requests.get(key) && requests.get(key) !== "pending" && !saved.has(key)) {
                const rows = JSON.parse(snapshot() || "{}"), old = requests.get(key);
                rows[key] ??= {group:old.id,summary:old.summary,past:old.past,cached:true};
                return JSON.stringify(rows);
            }
            if (saved.size >= 16 || requests.size >= 16 || [...saved.values(),...requests.values()].includes("pending")) return snapshot();
            if ([...saved.keys()].some(k => baseKey(k) === key || baseKey(k) === key+":0") || requests.has(key)) return snapshot();
            requests.set(key,"pending");
            const context = hint.Context.trim().slice(-320), tools = [hint.Tool];
            if (signal) {
                try { signal.set(new Map(saved).set(key,"pending")); }
                catch { signal = null; report("activity-reserve-failed"); }
            }
            let caption = null;
            try {
                const result = await service.generateActivityLabel({hostId:"local",context,tools,locale:document.documentElement.lang || navigator.language,cwd:hint.Cwd,
                    measurement:{threadId:id,turnId:turn,isRefinement:false}});
                if (result?.summary && result?.past) caption={id:"local:"+key,summary:result.summary,past:result.past};
            } catch { if (signal) report("service"); } finally {
                requests.set(key,caption);
                if (signal) {
                    let writing = false;
                    try {
                        const latest = signal.get();
                        if (latest.get(key) === "pending") {
                            const next = new Map(latest);
                            if (!compatible(latest,format)) {
                                next.delete(key);
                                report("activity-incompatible");
                            } else {
                                next.set(key,format === "structured" ? {context,tools,heading:caption} : caption);
                            }
                            writing = true;
                            signal.set(next);
                            if (caption && next.has(key)) report("ready");
                        }
                    } catch { report(writing ? "activity-write-failed" : "activity-read"); }
                }
            }
            if (!caption) return snapshot();
            const rows = JSON.parse(snapshot() || "{}");
            rows[key] ??= {group:caption.id,summary:caption.summary,past:caption.past,cached:true};
            return JSON.stringify(rows);
        } catch { report("activity-api"); return snapshot(); }
    }
    const initial = snapshot();
    if (background && hint?.Turn === turn && hint.Key && hint.Tool) return generate(background);
    if (!initial || initial !== previous) return initial;
    // Wait for the renderer to commit a new caption, including between tool events.
    return new Promise(resolve => {
        let timer;
        const observer = new MutationObserver(() => {
            if (!timer) timer = setTimeout(() => {
                timer = null;
                const wasForeground = foreground;
                const next = snapshot();
                if (next !== previous || wasForeground !== foreground) finish(next);
            }, 100);
        });
        function finish(value) {
            observer.disconnect();
            clearTimeout(timer);
            clearTimeout(timeout);
            resolve(value);
        }
        // Background writes need not change the foreground DOM.
        const timeout = setTimeout(() => finish(snapshot()), foreground ? 25000 : 1500);
        observer.observe(root, {subtree: true, childList: true, characterData: true});
    });
}
