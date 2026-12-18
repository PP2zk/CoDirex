async function installEffortDisplay(input, runtime, report) {
    if (location.origin !== "app://-" || window !== window.top) return "";
    const load = await runtime();
    if (!load) return "";
    const installed = Symbol.for("codirex.catalog-efforts");
    if (load[installed]) { report("ready"); return "ready"; }
    // Wait for Desktop's own picker chunk. Do not initialize unrelated modules.
    if (!load.c) { report("picker-cache"); return ""; }
    const cached = id => !!load.c[load.resolveID(id)];
    const available = () => cached("moNn") && cached("Q3tq");
    if (!available()) {
        const mounted = document.querySelector?.("[data-model-picker-guide-open]");
        report(mounted ? "picker-missing" : "picker-pending");
        const waiting = Symbol.for("codirex.waiting-for-picker");
        if (!load[waiting]) {
            let attempts = 0;
            load[waiting] = setInterval(() => {
                let ready;
                try { ready = available(); } catch { ready = false; }
                if (++attempts < 60 && !ready) return;
                clearInterval(load[waiting]);
                delete load[waiting];
                if (ready) installEffortDisplay(input, runtime, report).catch(()=>{});
            }, 500);
        }
        return "";
    }
    const labels = load("moNn"), visibility = load("Q3tq").p;
    const levels = load("dl1g").n;
    if (!Array.isArray(levels) || !levels.length || levels.some(level => typeof level !== "string" || !level) ||
        typeof visibility?.resolve !== "function" || typeof labels.$ !== "function") { report("picker-api"); return ""; }
    const tables = [labels.$(false), labels.$(true), labels.$(false,"work-slider"), labels.$(true,"work-slider")];
    if (tables.some(table => !table || levels.some(level => !table[level]?.id))) { report("picker-labels"); return ""; }

    // Keep the model's advertised options, order and values. The account's
    // display preference otherwise hides even supported levels like Max.
    const visible = new Set(levels);
    const patched = new WeakSet();
    function expose(signal) {
        if (!signal || patched.has(signal) || !Object.isExtensible(signal)) return signal;
        // React reads a derived signal through get(); non-React readers also use latest().
        for (const key of ["get", "latest"]) {
            const original = signal[key];
            if (typeof original !== "function") continue;
            Object.defineProperty(signal, key, {configurable:true, writable:true, value:function(...args) {
                const result = original.apply(this,args);
                return result instanceof Set ? visible : result;
            }});
        }
        patched.add(signal);
        return signal;
    }
    const resolve = visibility.resolve;
    visibility.resolve = function(...args) { return expose(resolve.apply(this,args)); };
    // A restored composer can already hold a resolved signal before attachment.
    const root = document.getElementById("root");
    const key = root && Object.keys(root).find(k => k.startsWith("__reactContainer$"));
    const pending = [root?.[key]?.stateNode?.current];
    while (pending.length) {
        const node = pending.pop();
        if (!node) continue;
        const scopes = node.memoizedProps?.value;
        if (node.type?.$$typeof === Symbol.for("react.context") && scopes instanceof Map) {
            for (const scope of scopes.values()) expose(scope?.cachedBindings?.get(visibility));
        }
        if (node.child) pending.push(node.child);
        if (node.sibling) pending.push(node.sibling);
    }
    for (const table of tables) for (const level of levels) {
        // A native localized message ID would override the new default text.
        table[level] = {id:"codirex.catalog."+level, defaultMessage:level==="xhigh"?"Extra High":level[0].toUpperCase()+level.slice(1)};
    }
    load[installed] = true;
    report("ready");
    return "ready";
}
