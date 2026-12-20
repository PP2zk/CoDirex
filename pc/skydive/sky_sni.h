#ifndef SKY_SNI_H
#define SKY_SNI_H
#include <string.h>
#include <stdlib.h>
typedef unsigned char octet;
static unsigned word16(const octet *p) {return (p[0]<<8)|p[1];}
static int dns_name(const octet *p,size_t n,char out[256]) {
    if(!n || n>253) return 0;
    unsigned len=0;
    int alpha=0;
    for(size_t i=0;i<n;i++) {
        unsigned c=p[i];
        if(c=='.') {
            if(!len || p[i-1]=='-') return 0;
            len=0;
            continue;
        }
        if((c>='a'&&c<='z')||(c>='A'&&c<='Z')) alpha=1;
        else if(!(c>='0'&&c<='9') && !(c=='-'&&len)) return 0;
        if(++len>63) return 0;
    }
    if(!alpha || !len || p[n-1]=='-') return 0;
    memcpy(out,p,n);out[n]=0;
    return 1;
}
static int read_hello(const octet *h,size_t n,char out[256]) {
    size_t i=38; // handshake header, legacy version and random
    if(n<=i || h[i]>32) return 0;
    i+=1+h[i];
    if(i+2>n) return 0;
    i+=2+word16(h+i);
    if(i>=n) return 0;
    i+=1+h[i];
    if(i+2>n || i+2+word16(h+i)!=n) return 0;
    i+=2;
    int found=0;
    while(i<n) {
        if(n-i<4) return 0;
        unsigned type=word16(h+i), size=word16(h+i+2);
        i+=4;
        if(size>n-i) return 0;
        if(type==0) {
            if(found || size<6 || word16(h+i)!=size-2 || h[i+2]!=0 ||
               word16(h+i+3)!=size-5 || !dns_name(h+i+5,size-5,out)) return 0;
            found=1;
        }
        i+=size;
    }
    return found;
}
// Assemble only the first handshake across complete TLS records.
// -1 means incomplete. The caller bounds both bytes and waiting time.
#define PEEK_LIMIT 65536
static int parse_records(const octet *data,size_t n,octet *hello,char out[256]) {
    size_t i=0, used=0;
    if(n>PEEK_LIMIT) return 0;
    while(i<n) {
        if(data[i]!=22) return 0;
        if(n-i<5) return -1;
        unsigned count=word16(data+i+3);
        if(data[i+1]!=3 || !count || count>16384) return 0;
        i+=5;
        if(count>n-i) return -1;
        memcpy(hello+used,data+i,count);
        used+=count;i+=count;
        if(hello[0]!=1) return 0;
        if(used>=4) {
            size_t need=4+(hello[1]<<16)+word16(hello+2);
            if(need>PEEK_LIMIT) return 0;
            if(used>=need) return read_hello(hello,need,out);
        }
    }
    return -1;
}
#ifdef _WIN32
static int peek_sni(SOCKET sock,char out[256]) {
    octet *buf=(octet*)malloc(2*PEEK_LIMIT);
    if(!buf) return 0;
    int result=0;
    ULONGLONG deadline=GetTickCount64()+1500;
    fd_set r;FD_ZERO(&r);FD_SET(sock,&r);
    struct timeval tv={1,500000};
    if(select(0,&r,NULL,NULL,&tv)>0) {
        int last=0;
        do {
            int n=recv(sock,(char*)buf,PEEK_LIMIT,MSG_PEEK);
            if(n<=0) break;
            if(n!=last) {
                result=parse_records(buf,n,buf+PEEK_LIMIT,out);
                if(result>=0 || n==PEEK_LIMIT) break;
                last=n;
            }
            Sleep(5);
        } while(GetTickCount64()<deadline);
    }
    free(buf);
    return result==1;
}
#endif
#endif
