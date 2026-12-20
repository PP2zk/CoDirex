#include "../route.h"
#include <cassert>
int main() {
    PROCESSENTRY32W sky{}, other{};
    sky.th32ParentProcessID=10; sky.th32ProcessID=31;
    other.th32ParentProcessID=11; other.th32ProcessID=32;
    auto valid=[](DWORD host,DWORD child){return host==10 && child==31;};
    assert(selectSky({10,11},{sky},valid)==31);
    assert(selectSky({11,10},{sky,other},valid)==31);
    assert(!selectSky({11},{sky},valid));
    assert(!selectSky({10,11},{sky,other},[](DWORD,DWORD){return true;}));

    assert(proxyPort(true,false,L"127.0.0.1:7897")==7897);
    assert(proxyPort(true,false,L"http=localhost:80;https=localhost:10801")==10801);
    assert(!proxyPort(false,false,L"127.0.0.1:7897"));
    assert(!proxyPort(true,true,L"127.0.0.1:7897"));
    for(auto bad : {L"127.0.0.1:65536",L"127.0.0.1:34010",L"127.0.0.1:8x",L"10.0.0.1:7897",L"http=localhost:7897"})
        assert(!proxyPort(true,false,bad));
    assert(clash(L"verge-mihomo.exe") && clash(L"Clash.exe") && !clash(L"not-clash.exe"));
}
