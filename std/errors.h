#define TEXT(s) ((q_String){(s), sizeof(s)-1, NULL})
#define OK(T,v) ((T){true,(v),TEXT("")})
#define ERR(T,v,msg) ((T){false,(v),TEXT(msg)})
