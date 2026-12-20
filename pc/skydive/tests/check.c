#include <winsock2.h>
#include <windows.h>
#include "../sky_sni.h"
__declspec(dllexport) int check(const octet *data,int len,char *name){
 octet hello[PEEK_LIMIT];
 return parse_records(data,len,hello,name);
}
