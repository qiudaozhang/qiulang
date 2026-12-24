// Typed storage. Only initialized elements own references.
typedef struct data_@C {
    size_t refs, len, cap;
    @V items[];
} *@C;
static @C keep_@C(@C a){
    if(a)retain(&a->refs,0);
    return a;
}
static void drop_@C(void *addr){
    @C a=*(@C*)addr;
    if(!a || --a->refs)return;
    for(size_t i=0;i<a->len;i++)drop_@V(&a->items[i]);
    deallocate(a);
}
static q_int size_@C(@C a){return a?(q_int)a->len:0;}
static q_int capacity_@C(@C a,int line){return a?(q_int)a->cap:0;}
static bool unique_@C(@C a,int line){return a && a->refs==1;}
static void allocate_@C(@C *slot,q_int cap,q_int source,int line){
    if(*slot || cap<=0 || (uint64_t)cap>(PTRDIFF_MAX-sizeof(**slot))/sizeof(@V))
        fail(source,"list too large");
    @C a=allocate(1,sizeof(*a)+cap*sizeof(@V),source);
    a->refs=1; a->cap=cap;
    *slot=a;
}
static void append_@C(@C *slot,@V value,int line){
    @C a=*slot;
    if(!unique_@C(a,line) || a->len>=a->cap)fail(line,"invalid list append");
    value=keep_@V(value);
    a->items[a->len++]=value;
}
static void check_@C(@C a,q_int i,q_int source,int line){
    checked_index(i,size_@C(a),source);
}
static @V get_@C(@C a,q_int i,int line){
    checked_index(i,size_@C(a),line);
    return a->items[i];
}
static void replace_@C(@C *slot,q_int i,@V value,int line){
    @C a=*slot;
    checked_index(i,size_@C(a),line);
    if(!unique_@C(a,line))fail(line,"shared list write");
    value=keep_@V(value);
    drop_@V(&a->items[i]);
    a->items[i]=value;
}
static void erase_@C(@C *slot,q_int i,int line){
    @C a=*slot;
    checked_index(i,size_@C(a),line);
    if(!unique_@C(a,line))fail(line,"shared list write");
    drop_@V(&a->items[i]);
    --a->len;
    memmove(a->items+i,a->items+i+1,(a->len-i)*sizeof(@V));
}
static void clear_@C(@C *slot,int line){drop_@C(slot); *slot=NULL;}
