// Executed inside the already open Desktop window. Only inspect its own module scripts.
async function evaluateDesktop(action, input) {
    let status = "", build = "";
    function report(code) { status = code; }
    // Desktop can renumber factories without changing their exports. Match the
    // registered code, never execute candidate modules to discover identities.
    const markers = {
        GaA7:["appServices:()=>"], OWtl:['"AppScope"',".chain.get("],
        OMIV:["getFeatureGate","values_updated","disableExposureLog","isNoop","checkGate("],
        Biv6:["created-thread-legacy-history","threadStatuses"],
        SPnB:["chatGptAuthenticatedAccountId$:()=>","chatGptAuthenticatedUserId$:"],
        kCjN:["Missing query client","readSignal","liveContext"],
        Kqqw:['"cumberbatch"',".setQueryDefaults(",".removeQueries("],
        RxZZ:["codex_appearance_theme","oai-locale","settings_ready"],
        B4HU:["composer-predictions-enabled","agentAccess"],
        vXOR:["requiredOnModels","guardian-approvals","q:function("],
        Y0tG:["requiredOnModels","q1:function("],
        xzPv:["permission-selection-by-host-id:"],
        NvK2:["config-derived-agent-mode-by-host-id","preferred-non-full-access-agent-mode-by-host-id"],
        Dgwo:[".forHost(",".onRpcBroken(","request-only"],
        YWOa:['"user-saved-config"',"queryKey","staleTime","},{J:"],
        cdei:["thread-title-app-tool-inventory","setThreadTitle"],
        Slyv:["durationMs","completedParts","audio/wav"],
        mpID:['"/transcribe"',"Transcription cancelled"],
        dl1g:['"minimal"','"xhigh"','"persistent"', "},{c:"],
        moNn:["composer.mode.local.reasoning.low.label","{$:function("],
        Q3tq:["reasoningEffortVisibility?.enabled"]
    };
    function compatible(load) {
        // Webpack appends factories when a chunk arrives. Cache misses too:
        // an unopened picker must not rescan every function on every poll.
        const key = Symbol.for("codirex.renderer.matches.v1");
        const cache = load[key] ??= new Map();
        function resolve(id) {
            const registry = load.m, required = markers[id];
            if (!registry || !required) return id;
            const known = registry[id];
            const matches = factory => {
                const source = String(factory);
                return required.every(marker => source.includes(marker));
            };
            if (known && matches(known)) return id;
            const keys = Object.keys(registry);
            const prior = cache.get(id);
            if (prior && prior.size === keys.length && prior.known === known &&
                registry[prior.id] === prior.factory) return prior.id;
            let found;
            for (const name of keys) {
                if (!matches(registry[name])) continue;
                if (found !== undefined) throw Error("Ambiguous Desktop module");
                found = name;
            }
            // Preserve the original direct route if only text changed. Callers
            // still validate the native exports and returned values.
            const result = found ?? id;
            cache.set(id,{id:result,size:keys.length,known,factory:registry[result]});
            return result;
        }
        return new Proxy(load, {
            apply(target, self, [id]) { return target.call(self,resolve(id)); },
            get(target, name) {
                if (name === "resolveID") return resolve;
                if (name === "factoryFor") return id => target.m?.[resolve(id)];
                return target[name];
            }
        });
    }
    async function runtime() {
        if (location.origin !== "app://-" || window !== window.top) return null;
        const scripts = Array.from(document.scripts).filter(s =>
            /^app:\/\/-\/assets\/\d+\.[a-f0-9]+\.js$/.test(s.src) &&
            (s.type === "module" || !s.type && s.src.startsWith("app://-/assets/348410.")));
        // The entry is normally last. The other initial chunks export modules only.
        for (const entry of scripts.reverse()) {
            try {
                const load = (await import(entry.src)).__webpack_require__;
                if (typeof load !== "function") continue;
                status = "";
                build = entry.src.split("/").pop();
                return compatible(load);
            } catch { report("import"); }
        }
        if (!status) report(scripts.length ? "runtime" : "entry");
        return null;
    }
    try {
        const value = await action(input, runtime, report);
        return {value, status, build};
    } catch {
        return {status:!status || status === "ready" ? "exception" : status, build};
    }
}
