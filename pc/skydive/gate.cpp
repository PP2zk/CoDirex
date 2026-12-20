#include "route.h"

// Setup may precede Skydive. Never return a routable process from this check.
extern "C" __declspec(dllexport) int CheckClash() {
    WSADATA data;
    if(WSAStartup(MAKEWORD(2,2),&data)) return 0;
    auto proxy=detect(0,true);
    bool ok=proxy.core && socks(proxy.port);
    WSACleanup();
    return ok;
}

// Non-elevated preflight. No driver dependency, traffic capture or firewall changes.
extern "C" __declspec(dllexport) int CheckRoute(DWORD parent, Route *result, bool probe) {
    WSADATA data;
    if(WSAStartup(MAKEWORD(2,2),&data)) return 0;
    *result=detect(parent);
    bool ok=result->sky && (!probe || socks(result->port));
    WSACleanup();
    return ok;
}
