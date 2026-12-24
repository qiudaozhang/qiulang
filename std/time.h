#include <time.h>
static @Number fn_now(int line){
    struct timespec ts;
    if(!timespec_get(&ts,TIME_UTC))return ERR(@Number,0,"clock unavailable");
    return OK(@Number,ts.tv_sec);
}
