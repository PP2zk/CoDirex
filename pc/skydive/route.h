#pragma once
#include <winsock2.h>
#include <ws2tcpip.h>
#include <windows.h>
#include <appmodel.h>
#include <tlhelp32.h>
#include <iphlpapi.h>
#include <winhttp.h>
#include <string>
#include <vector>
#include <algorithm>
#include <cwctype>
using std::wstring;

static wstring lower(wstring s) {
    for(auto &c : s) c = towlower(c);
    return s;
}

static unsigned proxyPort(bool enabled, bool pac, wstring proxy) {
    if (!enabled || pac) return 0;
    proxy = lower(proxy);
    if (proxy.find(L'=') != wstring::npos) {
        wstring https;
        for(size_t i=0, end; i<proxy.size(); i=end+1) {
            end=proxy.find_first_of(L"; \t",i);
            auto entry=proxy.substr(i,end-i);
            if(entry.find(L"https=")==0) {
                if(!https.empty()) return 0;
                https=entry.substr(6);
            }
            if(end==wstring::npos) break;
        }
        proxy=https;
    }
    auto colon=proxy.rfind(L':');
    auto host=proxy.substr(0,colon);
    if(colon==wstring::npos || (host!=L"127.0.0.1" && host!=L"localhost")) return 0;
    unsigned port=0;
    for(auto c : proxy.substr(colon+1)) {
        if(c<L'0'||c>L'9') return 0;
        port=10*port+c-L'0';
        if(port>65535) return 0;
    }
    return port==34010 ? 0 : port;
}

static unsigned systemPort() {
    DWORD enabled=0, size=sizeof enabled;
    if(RegGetValueW(HKEY_CURRENT_USER,L"Software\\Microsoft\\Windows\\CurrentVersion\\Internet Settings",
        L"ProxyEnable",RRF_RT_REG_DWORD,nullptr,&enabled,&size) || enabled!=1) return 0;
    WINHTTP_CURRENT_USER_IE_PROXY_CONFIG cfg{};
    if(!WinHttpGetIEProxyConfigForCurrentUser(&cfg)) return 0;
    auto port=proxyPort(enabled,cfg.lpszAutoConfigUrl && *cfg.lpszAutoConfigUrl,
                        cfg.lpszProxy ? cfg.lpszProxy : L"");
    GlobalFree(cfg.lpszProxy); GlobalFree(cfg.lpszProxyBypass); GlobalFree(cfg.lpszAutoConfigUrl);
    return port;
}

static bool clash(wstring name) {
    name=lower(name);
    for(auto n : {L"verge-mihomo.exe",L"verge-mihomo-alpha.exe",L"mihomo.exe",L"clash.exe",
                  L"clash-meta.exe",L"clash-win64.exe",L"clash-windows-amd64.exe",L"clash-meta-windows-amd64.exe"})
        if(name==n) return true;
    return false;
}

// Prefer a specific IPv4 bind. Go's dual-stack listener appears as [::].
static DWORD listener(unsigned port) {
    for(auto family : {AF_INET,AF_INET6}) {
        DWORD size=0;
        if(GetExtendedTcpTable(nullptr,&size,FALSE,family,TCP_TABLE_OWNER_PID_LISTENER,0)!=ERROR_INSUFFICIENT_BUFFER) return 0;
        std::vector<BYTE> data(size+4096);
        size=(DWORD)data.size();
        if(GetExtendedTcpTable(data.data(),&size,FALSE,family,TCP_TABLE_OWNER_PID_LISTENER,0)) return 0;
        DWORD any=0;
        if(family==AF_INET) {
            auto t=(MIB_TCPTABLE_OWNER_PID*)data.data();
            for(DWORD i=0;i<t->dwNumEntries;i++) {
                auto &r=t->table[i];
                if(ntohs((USHORT)r.dwLocalPort)!=port) continue;
                if(r.dwLocalAddr==htonl(INADDR_LOOPBACK)) return r.dwOwningPid;
                if(!r.dwLocalAddr) any=r.dwOwningPid;
            }
        } else {
            auto t=(MIB_TCP6TABLE_OWNER_PID*)data.data();
            for(DWORD i=0;i<t->dwNumEntries;i++) {
                auto &r=t->table[i];
                if(ntohs((USHORT)r.dwLocalPort)==port && !memcmp(r.ucLocalAddr,&in6addr_any,16)) any=r.dwOwningPid;
            }
        }
        if(any) return any;
    }
    return 0;
}

static wstring image(DWORD pid) {
    HANDLE h=OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION,FALSE,pid);
    wchar_t path[32768];
    DWORD n=_countof(path);
    if(!h) return {};
    bool ok=QueryFullProcessImageNameW(h,0,path,&n)!=0;
    CloseHandle(h);
    return ok ? wstring(path,n) : wstring();
}

struct Route {
    DWORD sky=0, core=0;
    unsigned port=0;
    bool operator==(const Route &r) const { return r.sky==sky && r.core==core && r.port==port; }
};

// A deep link briefly creates another desktop child. Only an actual
// Skydive parent can select the desktop, regardless of snapshot order.
template<class Verify>
static DWORD selectSky(const std::vector<DWORD>& desktops,
                       const std::vector<PROCESSENTRY32W>& children, Verify verify) {
    DWORD match=0;
    for(const auto& child : children) {
        auto pid=child.th32ParentProcessID;
        if(std::find(desktops.begin(),desktops.end(),pid)==desktops.end() ||
           !verify(pid,child.th32ProcessID)) continue;
        if(match) return 0; // ambiguous
        match=child.th32ProcessID;
    }
    return match;
}

static bool verifiedChild(DWORD desktop,DWORD sky) {
    auto path=image(desktop);
    if(path.empty()) return false;
    HANDLE app=OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION,FALSE,desktop);
    wchar_t family[256];
    UINT32 length=_countof(family);
    bool official=app && GetPackageFamilyName(app,&length,family)==ERROR_SUCCESS &&
                  !_wcsicmp(family,L"OpenAI.Codex_2p2nqsd0c76g0");
    if(app) CloseHandle(app);
    if(!official) return false;
    auto expected=path.substr(0,path.rfind(L'\\'))+L"\\resources\\skydive\\Skydive.exe";
    return !_wcsicmp(expected.c_str(),image(sky).c_str());
}

static Route detect(DWORD companion, bool proxyOnly=false) {
    unsigned port=systemPort();
    if(!port) return {};
    DWORD owner=listener(port);
    if(!owner) return {};
    auto snap=CreateToolhelp32Snapshot(TH32CS_SNAPPROCESS,0);
    if(snap==INVALID_HANDLE_VALUE) return {};
    PROCESSENTRY32W p{sizeof p};
    bool valid=false;
    std::vector<DWORD> desktops;
    std::vector<PROCESSENTRY32W> children;
    if(Process32FirstW(snap,&p)) do {
        if(p.th32ProcessID==owner) valid=clash(p.szExeFile);
        if(p.th32ParentProcessID==companion && (!_wcsicmp(p.szExeFile,L"ChatGPT.exe") || !_wcsicmp(p.szExeFile,L"Codex.exe")))
            desktops.push_back(p.th32ProcessID);
        if(!_wcsicmp(p.szExeFile,L"Skydive.exe")) children.push_back(p);
    } while(Process32NextW(snap,&p));
    CloseHandle(snap);
    if(!valid) return {};
    if(proxyOnly) return Route{0,owner,port};
    DWORD sky=selectSky(desktops,children,verifiedChild);
    return sky ? Route{sky,owner,port} : Route{};
}

static bool socks(unsigned port) {
    SOCKET s=socket(AF_INET,SOCK_STREAM,IPPROTO_TCP);
    if(s==INVALID_SOCKET) return false;
    DWORD ms=1200;
    setsockopt(s,SOL_SOCKET,SO_RCVTIMEO,(char*)&ms,sizeof ms);
    sockaddr_in addr{};
    addr.sin_family=AF_INET;
    addr.sin_addr.s_addr=htonl(INADDR_LOOPBACK);
    addr.sin_port=htons((USHORT)port);
    char reply[2]{};
    bool ok=!connect(s,(sockaddr*)&addr,sizeof addr) && send(s,"\5\1\0",3,0)==3 &&
            recv(s,reply,2,MSG_WAITALL)==2 && reply[0]==5 && reply[1]==0;
    closesocket(s);
    return ok;
}
