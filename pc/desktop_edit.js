async function submitDesktopForm({ID, TurnID, HeadID, Text, Commit, Prepare, Prompt, Answers}) {
    // Match only the current, mounted React tree in the desktop application.
    if (location.origin !== "app://-" || window !== window.top) return "unsupported";
    const root = document.getElementById("root");
    if (!root) return "unsupported";
    const key = Object.keys(root).find(k => k.startsWith("__reactContainer$"));
    const current = root[key]?.stateNode?.current;
    if (!current) return "unsupported";
    const pending = [current];
    let edit, head = false, timeline, target, recent, routed = false;
    let submit, fields;
    const expected = "/local/" + ID;
    const local = p => p?.conversationId === ID && p.hostId === "local" && !p.isReadOnly;
    while (pending.length) {
        const node = pending.pop();
        if (node.sibling) pending.push(node.sibling);
        if (node.tag === 22 && node.memoizedState != null) continue;
        if (node.child) pending.push(node.child);
        const p = node.memoizedProps;
        // Read the outer data router before its children. A retained transcript
        // can still be mounted while a different conversation is active.
        const state = p?.router?.state;
        if (!routed && typeof state?.location?.pathname === "string") {
            const destination = state.navigation?.location?.pathname;
            if (destination && destination !== expected) return "missing";
            if (!Prompt && destination === expected) return "loading";
            if (state.location.pathname !== expected)
                return destination === expected ? "loading" : "missing";
            routed = true;
        }
        if (Prompt) {
            // The native form converts selected labels and free text to the
            // desktop response and applies the answer to its own transcript.
            if (!p?.isImmediateResponse || typeof p.onSubmit !== "function" ||
                !Array.isArray(p.questionAndOptions) || p.submissionDisabled) continue;
            let owner = node.return;
            while (owner && !owner.memoizedProps?.pendingRequest) owner = owner.return;
            const panel = owner?.memoizedProps, pending = panel?.pendingRequest;
            if (!local(panel) || pending.type !== "userInput" || pending.awaitingReplay ||
                pending.isOnboardingDynamicInput || pending.environmentInput) continue;
            const item = pending.item;
            if (!item || item.completed || item.turnId !== TurnID || item.callId !== Prompt.ItemID ||
                item.requestId !== Prompt.RequestID) continue;
            if (item.questions?.length !== Prompt.Keys.length ||
                p.questionAndOptions.length !== Prompt.Keys.length ||
                item.questions.some((q,i) => q.id !== Prompt.Keys[i] ||
                    q.question !== p.questionAndOptions[i]?.question)) return "stale";
            if (submit && submit !== p.onSubmit) return "ambiguous";
            submit = p.onSubmit;
            fields = item.questions;
            continue;
        }
        // Desktop keeps the full loaded row list even when the target and
        // the latest turn cannot both fit in the virtualized viewport.
        if (p?.listRef && Array.isArray(p.entries)) {
            const rows = p.entries.filter(row => local(row) && row.turnId);
            if (rows.length) {
                if (timeline && timeline.memoizedProps.listRef !== p.listRef) return "ambiguous";
                timeline = node;
                target = rows.find(row => row.turnId === TurnID);
                recent = rows.find(row => row.isMostRecentTurn);
                if (recent && recent.turnId !== HeadID) return "stale";
                head ||= recent?.turnId === HeadID;
            }
        }
        if (!local(p)) continue;
        if (p.isMostRecentTurn && (p.mcpTurn ?? p.turn)?.turnId === HeadID) head = true;
        // The desktop already binds the turn ID and model and checks edit eligibility.
        if (p.turnId !== TurnID || p.mcpTurn?.turnId !== TurnID ||
            typeof p.onEditUserMessage !== "function" || p.mcpTurn.status === "inProgress") continue;
        if (edit && edit !== p.onEditUserMessage) return "ambiguous";
        edit = p.onEditUserMessage;
    }
    if (Prompt) {
        if (!submit) return routed ? "loading" : "missing";
        if (!Commit) return "ready";
        const values = [];
        for (const q of fields) {
            const value = Answers?.[q.id];
            if (typeof value !== "string" || !value.trim()) return "stale";
            const selected = q.options?.some(option => option.label === value);
            if (!selected && q.options?.length && !q.isOther) return "stale";
            values.push({selectedOptionId: selected ? value : null, freeformText: selected ? "" : value});
        }
        await submit(values);
        return "sent";
    }
    if (!edit || !head) {
        // Older clients without a router must show actual transcript evidence.
        if (!timeline) return routed || edit ? "loading" : "missing";
        if (Commit || !recent || edit) return "loading";
        if (!Prepare) return target ? "reveal" : "older";
        const list = timeline.memoizedProps.listRef.current;
        if (target) {
            if (!target.turnKey || typeof list?.scrollToKey !== "function") return "loading";
            await list.scrollToKey(target.turnKey);
            return "revealed";
        }
        // Use only the scroll handler belonging to this specific transcript.
        for (let parent = timeline.return; parent; parent = parent.return) {
            const owner = parent.memoizedProps;
            if (owner?.conversationId && owner.conversationId !== ID) break;
            if (owner?.active === false || owner?.hideTranscript || owner?.lockScroll) break;
            if (typeof owner?.onUserScrollToTop === "function") {
                await owner.onUserScrollToTop();
                return "paged";
            }
        }
        return "loading";
    }
    if (!Commit) return "ready";
    // After this boundary an exception cannot establish that nothing ran.
    try { await edit(Text); } catch { return "invokeError"; }
    return "sent";
}
