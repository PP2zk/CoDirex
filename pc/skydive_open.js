async function openSkydive(execute, runtime, report) {
    const load = await runtime();
    if (!load) return "no-runtime";
    const service = load("GaA7").appServices?.nightlyCompanion;
    if (typeof service?.open !== "function") {
        report("service");
        return "no-service";
    }
    report("ready");
    if (!execute) return "ready";
    try {
        await service.open();
        return "requested";
    } catch {
        return "rejected";
    }
}
