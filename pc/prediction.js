async function desktopSuggestion([id, turn, probe]) {
    if (location.origin !== "app://-" || window !== window.top) return "";
    // Resolve modules before reading the scope so a React commit during import
    // cannot invalidate a disk lookup at startup.
    let load;
    try {
        const entry = Array.from(document.scripts).find(s => s.src === "app://-/assets/348410.05d7693a3f.js");
        if (entry) load = (await import(entry.src)).__webpack_require__;
    } catch {}
    const root = document.getElementById("root");
    if (!root) return "";
    const key = Object.keys(root).find(k => k.startsWith("__reactContainer$"));
    const current = root[key]?.stateNode?.current;
    if (!current) return "";
    const pending = [current], expected = "/local/" + id;
    let router, routed = false;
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
            if (!probe && route.navigation?.location) return visible("");
            router = p.router;
            routed = route.location.pathname === expected;
        }
        if (!routed || probe) continue;
        // Read only the active composer's own plugin state. A stored prediction
        // can still exist when the plugin hides its decoration during typing.
        const view = p?.composerController?.view ?? p?.editor?.view;
        if (!view?.state || view.isDestroyed || view.composing ||
            !view.dom?.querySelector?.("[data-cumberbatch]")) continue;
        const plugin = view.state.plugins?.find?.(v => v.key?.startsWith("cumberbatch$"));
        const state = plugin?.getState(view.state), item = state?.prediction;
        if (!state?.hiddenForComposition && text(item)) return visible(item.text);
    }
    if (routed && !probe) return visible("");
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
        const target = {hostId:"local",threadId:id,latestTurnId:turn};
        const query = load("Kqqw").p(account,user,target);
        const value = app.queryClient.getQueryData(query);
        const state = app.queryClient.getQueryState(query);
        const suggestion = state?.isInvalidated ? "" : text(value);
        if (!probe && suggestion) return JSON.stringify({text:suggestion});
        // Only the authenticated query can confirm that Desktop accepted a sample.
        // The phone may consult disk for an absent background query, never a veto.
        if (!probe && (state || value !== undefined ||
            !reader.get(load("RxZZ").y,load("B4HU").W().enabled))) return "";
        return JSON.stringify({owner:JSON.stringify([account,user]),text:suggestion,
            responseId:suggestion ? value.responseId : undefined});
    } catch { return ""; }
}
