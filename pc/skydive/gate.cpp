#include "route.h"

// The relay binds the adapter's IPv4 address, not loopback or INADDR_ANY.
extern "C" __declspec(dllexport) DWORD RelayListener(const wchar_t* expected) {
    DWORD size=0;
    if(!expected || GetExtendedTcpTable(nullptr,&size,FALSE,AF_INET,TCP_TABLE_OWNER_PID_LISTENER,0)!=ERROR_INSUFFICIENT_BUFFER) return 0;
    std::vector<BYTE> buf(size+4096);
    size=(DWORD)buf.size();
    if(GetExtendedTcpTable(buf.data(),&size,FALSE,AF_INET,TCP_TABLE_OWNER_PID_LISTENER,0)) return 0;
    auto t=(MIB_TCPTABLE_OWNER_PID*)buf.data();
    for(DWORD i=0;i<t->dwNumEntries;i++) {
        auto &r=t->table[i];
        DWORD pid=r.dwOwningPid;
        if(ntohs((USHORT)r.dwLocalPort)==34010 && !_wcsicmp(expected,image(pid).c_str())) return pid;
    }
    return 0;
}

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
