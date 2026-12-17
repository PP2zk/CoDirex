function mountedChat(previous) {
    if (location.origin !== "app://-" || window !== window.top) return "";
    const root = document.getElementById("root");
    if (!root) return "";
    const key = Object.keys(root).find(k => k.startsWith("__reactContainer$"));
    let router;
    function inspect() {
        const current = root[key]?.stateNode?.current;
        if (!current) return "";
        let id;
        const nodes = [current];
        while (nodes.length) {
            const node = nodes.pop();
            if (node.sibling) nodes.push(node.sibling);
            if (node.tag === 22 && node.memoizedState != null) continue;
            if (node.child) nodes.push(node.child);
            const p = node.memoizedProps;
            if (!id && p?.router?.state?.location) {
                router = p.router;
                const {location, navigation} = router.state;
                if (navigation?.location) return "navigating";
                const match = /^\/local\/([a-f0-9-]+)$/i.exec(location.pathname);
                if (!match) return "other";
                id = match[1];
            }
            if (!id) continue;
            const local = row => row?.conversationId === id && row.hostId === "local" && row.turnId;
            if ((p?.listRef && Array.isArray(p.entries) && p.entries.some(local)) ||
                (local(p) && (p.mcpTurn ?? p.turn)?.turnId === p.turnId)) return id;
        }
        return id ? "loading:" + id : "";
    }
    const initial = inspect();
    if (previous == null || !initial || initial !== previous) return initial;
    return new Promise(resolve => {
        let timer;
        const observer = new MutationObserver(() => {
            // Token streaming on the same loaded route needs no transcript scan.
            if (timer) return;
            const state = router?.state;
            if (!state?.navigation?.location && state?.location?.pathname === "/local/" + previous) return;
            timer = setTimeout(() => {
                timer = null;
                const value = inspect();
                if (value !== previous) finish(value);
            }, 60);
        });
        function finish(value) {
            observer.disconnect();
            clearTimeout(timer);
            clearTimeout(timeout);
            resolve(value);
        }
        const timeout = setTimeout(() => finish(inspect()), 30000);
        observer.observe(root, {subtree:true, childList:true, characterData:true});
    });
}
