async function transcribePhoneRecording(audio, runtime, report) {
    if (location.origin !== "app://-" || window !== window.top) return null;
    const load = await runtime();
    if (!load) return null;
    // Desktop 26.1212 exports the audio-only operation separately from history and the composer.
    const audioFactory = load.factoryFor("Slyv"), endpoint = load.factoryFor("mpID");
    if (!audioFactory || !endpoint ||
        !String(audioFactory).includes("durationMs") || !String(endpoint).includes('"/transcribe"')) { report("audio-module"); return null; }
    const transcribe = load("Slyv").$;
    if (typeof transcribe !== "function") { report("audio-export"); return null; }
    report("ready");
    const bytes = Uint8Array.from(atob(audio), c => c.charCodeAt(0));
    // The desktop operation already retries transient failures. Never expose raw exceptions.
    const signal = AbortSignal.timeout(45000);
    try {
        const result = await transcribe(new Blob([bytes], {type:"audio/wav"}), {
            durationMs: (bytes.length - 44) / 32, signal
        });
        if (typeof result?.text !== "string") return {failure:"unexpected"};
        const text = result.text.trim();
        return text ? {text} : {failure:"empty"};
    } catch (e) {
        const status = e?.responseStatus || e?.status;
        const code = e?.errorCode ?? e?.code;
        if (signal.aborted || e?.name === "TimeoutError" || ["ERR_TIMED_OUT","ETIMEDOUT"].includes(code) ||
            status === 408 || status === 504) return {failure:"timeout"};
        if (status === 401) return {failure:"auth"};
        if (status === 403) return {failure:"denied"};
        if (status === 429 || code === "rate_limit_exceeded") return {failure:"limit"};
        if (code === "audio_too_short") return {failure:"short"};
        if (status >= 500 || ["engine_overloaded","model_overloaded","server_overloaded","overloaded"].includes(code)) return {failure:"service"};
        if (e?.errorKind === "network" || code === "network_error" || status === 0) return {failure:"network"};
        return {failure:"unexpected"};
    }
}
