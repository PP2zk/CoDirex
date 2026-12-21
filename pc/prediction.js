async function desktopSuggestion([id, turn, probe, payload], runtime, report) {
    if (location.origin !== "app://-" || window !== window.top) return "";
    // Resolve modules before reading the scope so a React commit during import
    // cannot invalidate a disk lookup at startup.
    const load = await runtime();
    const root = document.getElementById("root");
    if (!root) return "";
    const key = Object.keys(root).find(k => k.startsWith("__reactContainer$"));
    const current = root[key]?.stateNode?.current;
    if (!current) return "";
    const pending = [current], expected = "/local/" + id;
    let router, routed = false, suppressed = false;
    const scopes = new Set();
    function text(item) {
        if (!item || typeof item !== "object" || "kind" in item || item.sourceTurnId !== turn ||
            (item.sourceThreadId && item.sourceThreadId !== id) || typeof item.text !== "string") return "";
        return item.text;
    }
    const visible = text => JSON.stringify({foreground:true,text});
    while (pending.length) {
        const node = pending.pop();
        if (node.sibling) pending.push(node.sibling);
        if (node.tag === 22 && node.memoizedState != null) continue;
        if (node.child) pending.push(node.child);
        const p = node.memoizedProps;
        const route = p?.router?.state;
        if (p?.value instanceof Map && node.type?.$$typeof === Symbol.for("react.context")) {
            for (const scope of p.value.values()) if (scope?.token) scopes.add(scope);
        }
        if (!router && typeof route?.location?.pathname === "string") {
            if (!probe && route.navigation?.location) return "";
            router = p.router;
            routed = route.location.pathname === expected;
        }
        if (!routed || probe) continue;
        // Read only the active composer's own plugin state. A stored prediction
        // can still exist when the plugin hides its decoration during typing.
        const view = p?.composerController?.view ?? p?.editor?.view;
        if (!view?.state || view.isDestroyed) continue;
        const plugin = view.state.plugins?.find?.(v => v.key?.startsWith("cumberbatch$"));
        if (!plugin) continue;
        if (view.composing) { suppressed = true; continue; }
        const state = plugin.getState(view.state), item = state?.prediction;
        if (state?.hiddenForComposition || view.state.doc?.textContent) suppressed = true;
        else if (text(item) && view.dom?.querySelector?.("[data-cumberbatch]")) return visible(item.text);
    }
    // During remount the editor and decoration may be absent for one snapshot.
    if (routed && !probe) return suppressed ? visible("") : "";
    if (!probe && !router) return "";

    // Desktop 26.1212.2500 also writes completed background predictions to
    // AppScope. Only inspect existing query data. Never start a catch-up request.
    try {
        if (!load) return "";
        if ((!probe && (router.state.navigation?.location || router.state.location?.pathname === expected)) ||
            root[key]?.stateNode?.current !== current) return "";
        const token = load("OWtl").u;
        const apps = [...scopes].filter(s => s.token === token);
        if (apps.length !== 1) return "";
        const app = apps[0], auth = load("SPnB");
        const reader = load("kCjN").G(token,new Map([[token.id,app]]),app);
        const account = reader.get(auth.chatGptAuthenticatedAccountId$), user = reader.get(auth.o);
        if (!account || !user) return "";
        const client = app.queryClient;
        const attempts = Symbol.for("codirex.prediction.attempts");
        if (probe === "lookup" || probe === "restore") {
            const owner = JSON.stringify([account,user]);
            const active = () => routed && !router.state.navigation?.location &&
                router.state.location?.pathname === expected && root[key]?.stateNode?.current === current &&
                reader.get(auth.chatGptAuthenticatedAccountId$) === account && reader.get(auth.o) === user &&
                reader.get(load("RxZZ").y,load("B4HU").W().enabled);
            if (!active()) return "inactive";
            // Only Desktop can establish eligibility and the current turn. Never
            // create a query from a filename or replace a native sampling decision.
            const cache = client.getQueryCache();
            const queries = cache.findAll({queryKey:["cumberbatch",account,user]})
                .filter(q => {
                    const t = q.queryKey[3];
                    return t?.hostId === "local" && t.threadId === id && t.latestTurnId &&
                        q.getObserversCount() && client.getQueryState(load("Kqqw").p(account,user,t)) === q.state;
                });
            // The timeline can mount before its composer query. Listen only
            // on the disk restore path, never create or observe a query here.
            if (!queries.length && probe === "lookup" && payload > 0 && typeof cache.subscribe === "function") {
                const changed = await new Promise(resolve => {
                    const finish = found => {
                        clearTimeout(timer);
                        unsubscribe();
                        resolve(found);
                    };
                    const unsubscribe = cache.subscribe(({query}) => {
                        if (!Array.isArray(query?.queryKey)) return;
                        const [kind,a,u,target] = query.queryKey;
                        if (kind === "cumberbatch" && a === account && u === user &&
                            target?.hostId === "local" && target.threadId === id &&
                            target.latestTurnId && query.getObserversCount()) finish(true);
                    });
                    const timer = setTimeout(() => finish(false),payload);
                });
                if (!changed) return "unavailable";
                // Reacquire the current React tree, identity, turn and query
                // after the async boundary. Never restore from the event itself.
                return desktopSuggestion([id,turn,probe],runtime,report);
            }
            if (queries.length !== 1) return "unavailable";
            const [q] = queries, latest = q.queryKey[3].latestTurnId;
            let state = q.state;
            // Desktop starts its cache wait inside the query function. During
            // that delay only an initial, empty query can yield to a disk hit.
            const waiting = () => state.fetchStatus === "fetching" && state.status === "pending" &&
                state.data === undefined && state.dataUpdateCount === 0 && state.errorUpdateCount === 0 &&
                typeof q.cancel === "function";
            const eligible = () => active() && q.getObserversCount() && !client[attempts]?.has(q) &&
                client.getQueryState(q.queryKey) === state && !state.isInvalidated &&
                (waiting() || state.fetchStatus === "idle" && (state.status === "pending" && state.data === undefined ||
                    state.status === "success" && state.data === null));
            if (!eligible()) {
                if (probe !== "lookup") return "";
                if (state.isInvalidated) return "invalidated";
                if (state.data != null) return "present";
                return client[attempts]?.has(q) ? "sampled" : "busy";
            }
            const stamp = [state.dataUpdatedAt,state.dataUpdateCount,state.status].join("/");
            if (probe === "lookup") return JSON.stringify({owner,turn:latest,stamp});
            if (owner !== payload.owner || latest !== turn || stamp !== payload.stamp || !payload.text) return "";
            if (await load("GaA7").appServices.cumberbatch.isEnabledByRemoteConfig() !== true) return "disabled";
            if (!eligible()) return "";
            const early = waiting();
            if (early) {
                // Abort just this catch-up wait so its eventual null cannot
                // overwrite the accepted reply. Revalidate after cancellation.
                await q.cancel({revert:true});
                state = q.state;
                if (state.fetchStatus !== "idle" || state.status !== "pending" || !eligible()) return "";
            }
            client.setQueryData(q.queryKey,{text:payload.text,responseId:payload.responseId,
                sourceTurnId:turn,generationTrigger:"catch_up",requestedAt:Date.now()});
            report("ready");
            return early ? "restored-waiting" : "restored";
        }
        const target = {hostId:"local",threadId:id,latestTurnId:turn};
        const query = load("Kqqw").p(account,user,target);
        if (probe === true && payload === true) {
            const q = client.getQueryCache().find({queryKey:query,exact:true});
            if (q) (client[attempts] ??= new WeakSet()).add(q);
        }
        const value = app.queryClient.getQueryData(query);
        const state = app.queryClient.getQueryState(query);
        report("ready");
        const suggestion = state?.isInvalidated ? "" : text(value);
        if (!probe && suggestion) return JSON.stringify({text:suggestion});
        // Only the authenticated query can confirm that Desktop accepted a sample.
        // The phone may consult disk for an absent background query, never a veto.
        if (!probe) {
            if (!reader.get(load("RxZZ").y,load("B4HU").W().enabled)) return '{"clear":true}';
            if (state?.fetchStatus === "fetching" || state?.status === "pending" || state?.status === "error") return "";
            if (state || value !== undefined) return '{"clear":true}';
        }
        return JSON.stringify({owner:JSON.stringify([account,user]),text:suggestion,
            responseId:suggestion ? value.responseId : undefined});
    } catch { report("prediction-api"); return ""; }
}
