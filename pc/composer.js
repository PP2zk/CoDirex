async function desktopComposer([id, task]) {
    if (location.origin !== "app://-" || window !== window.top) return "";
    const entry = Array.from(document.scripts).find(s => s.src === "app://-/assets/348410.05d7693a3f.js");
    if (!entry) return "\0unavailable";
    const {__webpack_require__: load} = await import(entry.src);
    const root = document.getElementById("root");
    if (!root) return "\0unavailable";
    const key = Object.keys(root).find(k => k.startsWith("__reactContainer$"));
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
    if (scopes.size !== 1) return "\0unavailable";
    const [app] = scopes;
    const reader = load("kCjN").G(token,new Map([[token.id,app]]),app);
    const manager = load("Dgwo").V(reader,"local");
    if (task.Refresh) {
        await Promise.allSettled([
            app.queryClient.invalidateQueries({queryKey:[...load("YWOa").O,"local"]}),
            Promise.resolve().then(()=>manager.clearPrewarmedThreads())
        ]);
        return "done";
    }
    // Use Desktop's own input cleanup, provider selection, generation and fallback.
    // The companion commits the result after re-reading the authoritative name.
    const metadata = () => manager.getCachedConversationMetadata(id);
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
    await load("cdei").H(reader,adapter,{
        conversationId:id, cwd:task.Cwd || null,
        input:[{type:"text",text:task.Text,text_elements:[]}]
    });
    return title;
}
