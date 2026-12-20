#include "pch.h"
#include "route.h"
#include "sky_sni.h"
#include <shlwapi.h>
#include <netfw.h>
#include <atlbase.h>
#include <mutex>

constexpr unsigned localPort=34010;
static std::atomic<int> active{0};
using Key=std::pair<DWORD,USHORT>;
struct Flow {
    ndisapi::local_redirector redirect{localPort};
    ULONGLONG expires;
    bool pending=true, closing=false;
};

static wstring self;

struct Firewall {
    CComPtr<INetFwRules> rules;
    CComBSTR name{L"CoDirex Skydive TCP 34010"};
    bool installed=false;
    bool add(NET_LUID luid) {
        CComPtr<INetFwPolicy2> policy;
        CComPtr<INetFwRule> rule,existing;
        if(FAILED(policy.CoCreateInstance(__uuidof(NetFwPolicy2))) ||
           FAILED(policy->get_Rules(&rules))) return false;
        CComBSTR marker(L"CoDirex temporary Skydive listener v1");
        // The global singleton is held. A forced exit skips the destructor.
        // Only replace a marked rule for this exact executable and port.
        if(SUCCEEDED(rules->Item(name,&existing))) {
            CComBSTR path,ports,description;
            long protocol=0;
            NET_FW_RULE_DIRECTION direction{};
            NET_FW_ACTION action{};
            VARIANT_BOOL enabled=VARIANT_FALSE;
            if(!existing || FAILED(existing->get_Description(&description)) || !description || description!=marker ||
               FAILED(existing->get_ApplicationName(&path)) || !path || _wcsicmp(path,self.c_str()) ||
               FAILED(existing->get_Protocol(&protocol)) || protocol!=NET_FW_IP_PROTOCOL_TCP ||
               FAILED(existing->get_LocalPorts(&ports)) || !ports || wcscmp(ports,L"34010") ||
               FAILED(existing->get_Direction(&direction)) || direction!=NET_FW_RULE_DIR_IN ||
               FAILED(existing->get_Action(&action)) || action!=NET_FW_ACTION_ALLOW ||
               FAILED(existing->get_Enabled(&enabled)) || enabled!=VARIANT_TRUE ||
               FAILED(rules->Remove(name))) return false;
        }
        wchar_t alias[IF_MAX_STRING_SIZE+1];
        if(ConvertInterfaceLuidToAlias(&luid,alias,_countof(alias))) return false;
        CComVariant interfaces;
        interfaces.parray=SafeArrayCreateVector(VT_VARIANT,0,1);
        if(!interfaces.parray) return false;
        interfaces.vt=VT_ARRAY|VT_VARIANT;
        LONG zero=0;
        CComVariant iface(alias);
        if(FAILED(SafeArrayPutElement(interfaces.parray,&zero,&iface))) return false;
        long profiles=0;
        installed=SUCCEEDED(policy->get_CurrentProfileTypes(&profiles)) && profiles &&
            SUCCEEDED(rule.CoCreateInstance(__uuidof(NetFwRule))) &&
            SUCCEEDED(rule->put_Name(name)) && SUCCEEDED(rule->put_Description(marker)) && SUCCEEDED(rule->put_ApplicationName(CComBSTR(self.c_str()))) &&
            SUCCEEDED(rule->put_Protocol(NET_FW_IP_PROTOCOL_TCP)) &&
            SUCCEEDED(rule->put_LocalPorts(CComBSTR(L"34010"))) &&
            SUCCEEDED(rule->put_Direction(NET_FW_RULE_DIR_IN)) &&
            SUCCEEDED(rule->put_Interfaces(interfaces)) && SUCCEEDED(rule->put_Profiles(profiles)) &&
            SUCCEEDED(rule->put_Action(NET_FW_ACTION_ALLOW)) && SUCCEEDED(rule->put_Enabled(VARIANT_TRUE)) &&
            SUCCEEDED(rules->Add(rule));
        return installed;
    }
    ~Firewall() { if(installed) rules->Remove(name); }
};

static bool owns(DWORD pid, DWORD src, DWORD dst, USHORT sport, USHORT dport) {
    DWORD bytes=0;
    if(GetExtendedTcpTable(nullptr,&bytes,FALSE,AF_INET,TCP_TABLE_OWNER_PID_ALL,0)!=ERROR_INSUFFICIENT_BUFFER) return false;
    std::vector<BYTE> buf(bytes+4096);
    bytes=(DWORD)buf.size();
    if(GetExtendedTcpTable(buf.data(),&bytes,FALSE,AF_INET,TCP_TABLE_OWNER_PID_ALL,0)) return false;
    auto rows=(MIB_TCPTABLE_OWNER_PID*)buf.data();
    for(DWORD i=0;i<rows->dwNumEntries;i++) {
        const auto& row=rows->table[i];
        if(row.dwOwningPid==pid && row.dwLocalAddr==src && row.dwRemoteAddr==dst &&
           row.dwLocalPort==sport && row.dwRemotePort==dport) return true;
    }
    return false;
}

static bool sendAll(SOCKET s,const char* data,int n) {
    while(n>0) {
        int sent=send(s,data,n,0);
        if(sent<=0) return false;
        data+=sent;
        n-=sent;
    }
    return true;
}

static void forward(SOCKET client, SOCKET server, Route target, DWORD parent, DWORD destination) {
    char host[256]{};
    bool named=peek_sni(client,host)!=0;
    if(!(detect(parent)==target)) return;
    sockaddr_in upstream{};
    upstream.sin_family=AF_INET;
    upstream.sin_addr.s_addr=htonl(INADDR_LOOPBACK);
    upstream.sin_port=htons((USHORT)target.port);
    DWORD ms=4000;
    for(SOCKET s:{client,server}) {
        setsockopt(s,SOL_SOCKET,SO_RCVTIMEO,(char*)&ms,sizeof ms);
        setsockopt(s,SOL_SOCKET,SO_SNDTIMEO,(char*)&ms,sizeof ms);
    }
    char reply[260]{};
    if(connect(server,(sockaddr*)&upstream,sizeof upstream) || !sendAll(server,"\5\1\0",3) ||
       recv(server,reply,2,MSG_WAITALL)!=2 || reply[0]!=5 || reply[1]!=0) return;
    std::string req("\5\1\0",3);
    if(named) {
        req+='\3';
        req+=(char)strlen(host);
        req+=host;
    } else {
        req+='\1';
        req.append(reinterpret_cast<const char*>(&destination),4);
    }
    req.append("\x01\xbb",2);
    if(!sendAll(server,req.data(),(int)req.size()) || recv(server,reply,4,MSG_WAITALL)!=4 ||
        reply[0]!=5 || reply[1]!=0) return;
    int n=reply[3]==1?4:reply[3]==4?16:0;
    if(reply[3]==3 && recv(server,reply,1,0)==1) n=(unsigned char)reply[0];
    if(!n || recv(server,reply,n+2,MSG_WAITALL)!=n+2) return;
    for(;;){
        fd_set set;
        FD_ZERO(&set);FD_SET(client,&set);FD_SET(server,&set);
        if(select(0,&set,nullptr,nullptr,nullptr)<=0) return;
        for(SOCKET s:{client,server}) if(FD_ISSET(s,&set)){
            char data[16384];
            int len=recv(s,data,sizeof data,0);
            if(len<=0 || !sendAll(s==client?server:client,data,len)) return;
        }
    }
}

struct Interface {
    NET_LUID luid{};
    IN_ADDR address{};
    char id[40]{};
    bool resolve() {
        SOCKADDR_INET dest{},src{};
        dest.Ipv4.sin_family=AF_INET;
        dest.Ipv4.sin_addr.s_addr=htonl(0xcb007101); // Route lookup only.
        MIB_IPFORWARD_ROW2 route{};
        GUID guid{};
        wchar_t text[40];
        if(GetBestRoute2(nullptr,0,nullptr,&dest,0,&route,&src) ||
           !src.Ipv4.sin_addr.s_addr || ConvertInterfaceLuidToGuid(&route.InterfaceLuid,&guid) ||
           !StringFromGUID2(guid,text,40)) return false;
        luid=route.InterfaceLuid;
        address=src.Ipv4.sin_addr;
        return WideCharToMultiByte(CP_UTF8,0,text+1,36,id,36,nullptr,nullptr)==36;
    }
};

using Filter=ndisapi::simple_packet_filter;

// Only a verified outbound SYN creates a mapping. A listener peer can claim it once.
class Connections {
    std::mutex guard;
    std::map<Key,Flow> flows;
public:
    bool claim(Key key) {
        std::lock_guard<std::mutex> lock(guard);
        auto it=flows.find(key);
        if(it==flows.end() || !it->second.pending || it->second.expires<=GetTickCount64())  return false;
        it->second.pending=false;
        return true;
    }

    template<typename Owner>
    Filter::packet_action process(INTERMEDIATE_BUFFER& buf,DWORD address,Owner isOwner) {
        constexpr auto pass=Filter::packet_action::pass;
        if(buf.m_Length<54) return pass;
        auto eth=(ether_header_ptr)buf.m_IBuffer;
        if(ntohs(eth->h_proto)!=ETH_P_IP) return pass;
        auto ip=(iphdr_ptr)(eth+1);
        if(ip->ip_hl!=5 || ip->ip_p!=IPPROTO_TCP || ip->ip_src.s_addr!=address ||
           (ntohs(ip->ip_off)&0x3fff) || ntohs(ip->ip_len)<40 || ntohs(ip->ip_len)+14>buf.m_Length) return pass;
        auto tcp=(tcphdr_ptr)((char*)ip+20);
        bool reverse=tcp->th_sport==htons(localPort);
        Key key{ip->ip_dst.s_addr,reverse?tcp->th_dport:tcp->th_sport};
        if(!reverse && tcp->th_dport!=htons(443)) return pass;
        const auto now=GetTickCount64();
        const bool syn=!reverse && (tcp->th_flags&(TH_SYN|TH_ACK))==TH_SYN;
        const bool owned=syn && isOwner(key);
        std::lock_guard<std::mutex> lock(guard);
        if(syn) {
            flows.erase(key);
            if(!owned) return pass;
            for(auto it=flows.begin();it!=flows.end();)
                if(it->second.expires<=now) it=flows.erase(it); else ++it;
            if(flows.size()>=256) return pass;
            flows.try_emplace(key);
        }
        auto it=flows.find(key);
        if(it==flows.end() || (!syn && it->second.expires<=now)) return pass;
        auto& flow=it->second;
        if(tcp->th_flags&(TH_FIN|TH_RST)) flow.closing=true;
        flow.expires=now+(flow.pending || flow.closing ? 30000ULL : 7200000ULL);
        auto& redirect=flow.redirect;
        if(reverse?redirect.process_server_to_client_packet(buf):redirect.process_client_to_server_packet(buf)){
            CNdisApi::RecalculateTCPChecksum(&buf);
            CNdisApi::RecalculateIPChecksum(&buf);
            buf.m_dwDeviceFlags=PACKET_FLAG_ON_RECEIVE;
        }
        return pass;
    }
};

static int serve(DWORD parent,HANDLE lifetime,HANDLE life,Route target) {
    Interface nic;
    if(!nic.resolve()) return 5;
    SOCKET srv=socket(AF_INET,SOCK_STREAM,0);
    sockaddr_in local{};
    local.sin_family=AF_INET;
    local.sin_port=htons(localPort);
    local.sin_addr=nic.address;
    BOOL exclusive=TRUE;
    if(setsockopt(srv,SOL_SOCKET,SO_EXCLUSIVEADDRUSE,(char*)&exclusive,sizeof exclusive) ||
       bind(srv,(sockaddr*)&local,sizeof local)) return 6;
    Connections flows;
    Filter filter(nullptr,[&](HANDLE, INTERMEDIATE_BUFFER& buf){
        return flows.process(buf,local.sin_addr.s_addr,[&](Key key) {
            return WaitForSingleObject(life,0)==WAIT_TIMEOUT &&
                   owns(target.sky,local.sin_addr.s_addr,key.first,key.second,htons(443));
        });
    });
    if(!filter.IsDriverLoaded()) return 7;
    const auto& adapters=filter.get_interface_list();
    size_t i=0;
    while(i<adapters.size() && !StrStrIA(adapters[i]->get_internal_name().c_str(),nic.id)) i++;
    if(i==adapters.size()) return 8;
    ADAPTER_MODE mode{};
    mode.hAdapterHandle=adapters[i]->get_adapter();
    if(!filter.GetAdapterMode(&mode) || mode.dwFlags) return 12;
    Firewall firewall;
    if(!firewall.add(nic.luid)) return 14;
    if(listen(srv,12)) return 6;
    if(!(detect(parent)==target) || !filter.start_filter(i)) return 15;
    // The SDK cannot stop the worker until its thread leaves the starting state.
    while(filter.get_filter_state()==Filter::filter_state::starting) Sleep(1);
    int result=0;
    while(WaitForSingleObject(lifetime,0)==WAIT_TIMEOUT &&
          WaitForSingleObject(life,0)==WAIT_TIMEOUT) {
        auto current=detect(parent);
        if(!(current==target)) { result=current.sky ? 17 : 16; break; }
        fd_set set;FD_ZERO(&set);FD_SET(srv,&set);
        timeval timeout{0,250000};
        int ready=select(0,&set,nullptr,nullptr,&timeout);
        if(ready==SOCKET_ERROR) { result=18; break; }
        if(!ready) continue;
        sockaddr_in peer{};
        int len=sizeof peer;
        SOCKET client=accept(srv,(sockaddr*)&peer,&len);
        if(client==INVALID_SOCKET) continue;
        {
            if(active>=64 || !flows.claim({peer.sin_addr.s_addr,peer.sin_port})) {
                closesocket(client);
                continue;
            }
        }
        active++;
        std::thread([=]{
            SOCKET server=socket(AF_INET,SOCK_STREAM,0);
            if(server!=INVALID_SOCKET){
                forward(client,server,target,parent,peer.sin_addr.s_addr);
                closesocket(server);
            }
            closesocket(client);
            active--;
        }).detach();
    }
    filter.stop_filter();
    closesocket(srv);
    return result;
}

static int relay(DWORD parent,HANDLE lifetime,Route target) {
    if(!target.sky || WaitForSingleObject(lifetime,0)!=WAIT_TIMEOUT || !(detect(parent)==target) || !socks(target.port)) return 10;
    auto mutex=CreateMutexW(nullptr,TRUE,L"Global\\CoDirex.SkydiveRelay");
    if(!mutex || GetLastError()==ERROR_ALREADY_EXISTS) return 11;
    HANDLE life=OpenProcess(SYNCHRONIZE,FALSE,target.sky);
    if(!life) return 4;
    int result=serve(parent,lifetime,life,target);
    CloseHandle(life);
    return result;
}

// On-demand task. No paths, commands or network targets are passed by the caller.
int wmain() {
    SetDllDirectoryW(L"");
    self=image(GetCurrentProcessId());
    WSADATA data;
    if(WSAStartup(MAKEWORD(2,2),&data) || FAILED(CoInitializeEx(nullptr,COINIT_APARTMENTTHREADED))) return 2;
    DWORD session=0;
    if(!ProcessIdToSessionId(GetCurrentProcessId(),&session) || !systemPort()) return 0;
    auto snap=CreateToolhelp32Snapshot(TH32CS_SNAPPROCESS,0);
    if(snap==INVALID_HANDLE_VALUE) return 3;
    PROCESSENTRY32W p{sizeof p};
    int result=0;
    if(Process32FirstW(snap,&p)) do {
        DWORD other=0;
        if(_wcsicmp(p.szExeFile,L"CoDirex.exe") || !ProcessIdToSessionId(p.th32ProcessID,&other) || other!=session) continue;
        HANDLE lifetime=OpenProcess(SYNCHRONIZE,FALSE,p.th32ProcessID);
        if(!lifetime) continue;
        Route r=detect(p.th32ProcessID);
        if(r.sky) result=relay(p.th32ProcessID,lifetime,r);
        CloseHandle(lifetime);
        if(r.sky) break;
    } while(Process32NextW(snap,&p));
    CloseHandle(snap);
    return result;
}
