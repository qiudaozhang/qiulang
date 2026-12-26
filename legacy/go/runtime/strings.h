// A null owner denotes a literal. Heap strings are immutable UTF-8 slices.
static q_String keep_q_String(q_String s){
    if(s.owner) retain(&s.owner->refs,0);
    return s;
}
static void drop_q_String(void *addr){
    str_storage *owner=((q_String*)addr)->owner;
    if(owner && !--owner->refs) deallocate(owner);
}
static q_String string_alloc(size_t len,int line){
    if(len>PTRDIFF_MAX-sizeof(str_storage)) fail(line,"string too large");
    str_storage *p=allocate(1,sizeof(*p)+len,line);
    p->refs=1;
    return (q_String){p->bytes,len,p};
}
static q_String concat(q_String a,q_String b,int line){
    if(a.len>PTRDIFF_MAX-b.len) fail(line,"string too large");
    q_String s=string_alloc(a.len+b.len,line);
    memcpy(s.owner->bytes,a.data,a.len);
    memcpy(s.owner->bytes+a.len,b.data,b.len);
    return s;
}
static q_String append_int(q_String prefix,q_int n,int line){
    char buf[32];
    int len=snprintf(buf,sizeof(buf),"%" PRId64,n);
    return concat(prefix,(q_String){buf,(size_t)len,NULL},line);
}
static q_String string_int(q_int n,int line){
    return append_int((q_String){"",0,NULL},n,line);
}
static q_String string_bool(q_bool b,int line){
    return b?(q_String){"true",4,NULL}:(q_String){"false",5,NULL};
}
static bool rune_start(char c){return (c & 0xc0)!=0x80;}
static q_int string_length(q_String s){
    q_int n=0;
    for(size_t i=0;i<s.len;i++) n+=rune_start(s.data[i]);
    return n;
}
static q_String string_sub(q_String s,q_int first,q_int end,int line){
    if(first<0 || first>end) fail(line,"invalid substring range");
    q_int pos=0;
    size_t start=0;
    for(size_t i=0;i<=s.len;i++){
        if(i<s.len && !rune_start(s.data[i])) continue;
        if(pos==first) start=i;
        if(pos==end){
            s.data+=start;
            s.len=i-start;
            return keep_q_String(s);
        }
        pos++;
    }
    fail(line,"invalid substring range");
}
static bool string_contains(q_String s,q_String needle){
    if(needle.len>s.len) return false;
    for(size_t i=0;i<=s.len-needle.len;i++)
        if(!memcmp(s.data+i,needle.data,needle.len)) return true;
    return false;
}
static q_int keep_q_int(q_int n){return n;}
static q_bool keep_q_bool(q_bool b){return b;}
static void drop_q_int(void *v){}
static void drop_q_bool(void *v){}
static size_t hash_q_int(q_int k){
    uint64_t x=(uint64_t)k;
    x=(x^(x>>30))*UINT64_C(0xbf58476d1ce4e5b9);
    x=(x^(x>>27))*UINT64_C(0x94d049bb133111eb);
    return (size_t)(x^(x>>31));
}
static size_t hash_q_bool(q_bool b){return (size_t)b;}
static size_t hash_q_String(q_String s){
    uint64_t h=UINT64_C(14695981039346656037);
    for(size_t i=0;i<s.len;i++) h=(h^(unsigned char)s.data[i])*UINT64_C(1099511628211);
    return (size_t)h;
}
static bool equal_q_int(q_int a,q_int b){return a==b;}
static bool equal_q_bool(q_bool a,q_bool b){return a==b;}
static bool equal_q_String(q_String a,q_String b){return same(a,b);}
static bool valid_utf8(const unsigned char *p,size_t n){
    while(n){
        unsigned c=*p++;n--;
        if(c<128)continue;
        if(c<194 || c>244)return false;
        unsigned more=c<224?1:c<240?2:3;
        if(n<more || (c==224 && *p<160) || (c==237 && *p>=160) ||
           (c==240 && *p<144) || (c==244 && *p>=144))return false;
        n-=more;
        while(more--)if((*p++ & 192)!=128)return false;
    }
    return true;
}
static q_String string_bytes(rt_bytes bytes,bool final_local,int line){
    if(!bytes.len)return (q_String){"",0,NULL};
    if(!valid_utf8(bytes.data,bytes.len))fail(line,"invalid UTF-8");
    if(final_local && bytes.owner)
        return keep_q_String((q_String){bytes.owner->bytes,bytes.len,bytes.owner});
    q_String out=string_alloc(bytes.len,line);
    memcpy(out.owner->bytes,bytes.data,bytes.len);
    return out;
}
static q_int string_byte(q_String s,q_int i,int line){
    return (unsigned char)s.data[checked_index(i,s.len,line)];
}
static q_String string_byte_slice(q_String s,q_int start,q_int end,int line){
    if(start<0 || end<start || (uint64_t)end>s.len ||
       ((size_t)start<s.len && !rune_start(s.data[start])) ||
       ((size_t)end<s.len && !rune_start(s.data[end])))
        fail(line,"invalid UTF-8 slice");
    s.data+=start;
    s.len=end-start;
    return keep_q_String(s);
}
