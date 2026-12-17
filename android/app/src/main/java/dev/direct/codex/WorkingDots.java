package dev.direct.codex;

final class WorkingDots {
    private WorkingDots() {}

    // Vertical offsets in the 24-unit icon. Each dot dips, rises and settles.
    static float offset(long frameMs, int dot) {
        long t=Math.floorMod(frameMs-100L*dot,1000L);
        if (t<150) return 1.2f*t/150;
        if (t<450) return 1.2f-3.2f*(t-150)/300;
        if (t<600) return -2f+2f*(t-450)/150;
        return 0;
    }
}
