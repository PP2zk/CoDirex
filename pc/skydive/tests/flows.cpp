// Replay synthetic frames through the production callback without opening a driver.
#include "../relay.cpp"

int main() {
    Connections flows;
    INTERMEDIATE_BUFFER buf{};
    buf.m_Length=54;
    auto eth=(ether_header_ptr)buf.m_IBuffer;
    eth->h_proto=htons(ETH_P_IP);
    auto ip=(iphdr_ptr)(eth+1);
    ip->ip_hl=5;
    ip->ip_v=4;
    ip->ip_p=IPPROTO_TCP;
    ip->ip_len=htons(40);
    auto tcp=(tcphdr_ptr)((char*)ip+20);
    const auto local=htonl(0xc0000201);
    Key key{htonl(0xcb007101),htons(59090)};
    auto packet=[&](bool owner,int flags,USHORT src,USHORT dst) {
        ip->ip_src.s_addr=local;
        ip->ip_dst.s_addr=key.first;
        tcp->th_flags=flags;
        tcp->th_sport=src;
        tcp->th_dport=dst;
        buf.m_dwDeviceFlags=PACKET_FLAG_ON_SEND;
        flows.process(buf,local,[&](Key k){assert(k==key);return owner;});
        return buf.m_dwDeviceFlags==PACKET_FLAG_ON_RECEIVE;
    };
    auto https=htons(443),relayPort=htons(localPort);
    assert(!packet(false,TH_SYN,key.second,https) && !flows.claim(key));
    assert(!packet(true,TH_SYN,key.second,htons(80)));
    assert(!packet(true,TH_ACK,key.second,https));
    for(int repeat=0;repeat<2;repeat++) {
        assert(packet(true,TH_SYN,key.second,https));
        assert(tcp->th_dport==relayPort && ip->ip_src.s_addr==key.first);
    }
    assert(packet(false,TH_SYN|TH_ACK,relayPort,key.second) && tcp->th_sport==https);
    assert(!flows.claim({key.first,htons(59091)}));
    assert(flows.claim(key) && !flows.claim(key));
    assert(packet(true,TH_ACK,key.second,https));
    assert(!packet(false,TH_SYN,key.second,https));
    assert(!packet(false,TH_ACK,relayPort,key.second));
    std::cout<<"Skydive flow replay passed"<<std::endl;
}
