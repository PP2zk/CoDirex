async function desktopComposer([id, task], runtime, report) {
    if (location.origin !== "app://-" || window !== window.top) return "";
    const load = await runtime();
    if (!load) return "\0unavailable";
    const root = document.getElementById("root");
    if (!root) return "\0unavailable";
    const key = Object.keys(root).find(k => k.startsWith("__reactContainer$"));
    report("composer-api");
    const token = load("OWtl").u, scopes = new Set(), nodes = [root[key]?.stateNode?.current];
    while (nodes.length) {
        const node = nodes.pop();
        if (!node) continue;
        if (node.sibling) nodes.push(node.sibling);
        if (node.tag === 22 && node.memoizedState != null) continue;
        if (node.child) nodes.push(node.child);
        const value = node.memoizedProps?.value;
        if (value instanceof Map && node.type?.$$typeof === Symbol.for("react.context")) {
            for (const scope of value.values()) if (scope?.token === token) scopes.add(scope);
        }
    }
    if (scopes.size !== 1) { report(""); return "\0unavailable"; }
    const [app] = scopes;
    const reader = load("kCjN").G(token,new Map([[token.id,app]]),app);
    report("");
    if (task.PermissionPreference) {
        // Read the signed-in owner's local New Chat choice, never the visible thread.
        try {
            if (task.RequiredModels?.length) {
                // Only Desktop decides whether model-specific review is mandatory.
                const requiresReview = (load.factoryFor("vXOR") && load("vXOR").q) || load("Y0tG").q1;
                report("ready");
                if (requiresReview({autoReview:{requiredOnModels:task.RequiredModels}},task.Model))
                    return "agent:guardian-approvals";
            }
            async function ensure(id, legacyChunk) {
                if (load.factoryFor(id)) return;
                // Both preferences ship in 632354 on 26.1215. Older builds split them.
                for (const chunk of [legacyChunk, 632354]) {
                    if (load.u?.(chunk)?.includes(".undefined.")) continue;
                    try { await load.e(chunk); } catch { continue; }
                    if (load.factoryFor(id)) return;
                }
            }
            await ensure("xzPv",307804);
            let choice = reader.get(load("xzPv").B,"local");
            report("ready");
            if (choice === null) {
                await ensure("NvK2",153300);
                const legacy = load("NvK2");
                const mode = reader.get(legacy.m)?.local;
                if (!mode || mode === reader.get(legacy.R)?.local) return "server-default";
                choice = {kind:"agent-mode",agentMode:mode};
            }
            if (choice?.kind === "profile" && choice.profileId && !choice.profileId.startsWith(":"))
                return "profile:"+choice.profileId;
            if (choice?.kind === "server-default" || choice?.kind === "custom" ||
                (choice?.kind === "agent-mode" && choice.agentMode === "custom")) return "server-default";
            if (choice?.kind === "agent-mode" && typeof choice.agentMode === "string")
                return "agent:"+choice.agentMode;
            report("permission-api");
        } catch { report("permission-api"); }
        return "\0unavailable";
    }
    report("composer-api");
    const manager = load("Dgwo").V(reader,"local");
    if (task.Refresh) {
        if (typeof manager?.clearPrewarmedThreads !== "function") return "";
        const results = await Promise.allSettled([
            app.queryClient.invalidateQueries({queryKey:[...load("YWOa").O,"local"]}),
            Promise.resolve().then(()=>manager.clearPrewarmedThreads())
        ]);
        report(results.some(r => r.status === "rejected") ? "service" : "ready");
        return "done";
    }
    // Use Desktop's own input cleanup, provider selection, generation and fallback.
    // The companion commits the result after re-reading the authoritative name.
    if (typeof manager?.getCachedConversationMetadata !== "function") return "";
    const metadata = () => manager.getCachedConversationMetadata(id);
    report("service");
    const existing = await metadata();
    if (existing?.title || (existing?.modelProvider && existing.modelProvider !== task.Provider)) return "";
    let title = "";
    const adapter = {
        getHostId: () => "local",
        getCachedConversationMetadata: async () => ({modelProvider:task.Provider,...await metadata()}),
        sendRequest: (...args) => manager.sendRequest(...args),
        listMcpServers: (...args) => manager.listMcpServers(...args),
        setThreadTitle: async (target,name,options) => {
            if (target !== id || (await metadata())?.title) return false;
            if (options?.persist !== false) title = name;
            return true;
        }
    };
    report("title-api");
    const generate = load("cdei").H;
    if (typeof generate !== "function") return "";
    report("service");
    await generate(reader,adapter,{
        conversationId:id, cwd:task.Cwd || null,
        input:[{type:"text",text:task.Text,text_elements:[]}]
    });
    report("ready");
    return title;
}
