// Typed slots. Only live entries own their key and value.
typedef struct {unsigned char state; @K key; @V value;} entry_@C;
typedef struct data_@C {
    size_t refs,len,cap,used;
    entry_@C items[];
} *@C;
static @C keep_@C(@C a){
    if(a)retain(&a->refs,0);
    return a;
}
static void destroy_@C(entry_@C *e){
    drop_@K(&e->key);
    drop_@V(&e->value);
    e->state=2;
}
static void drop_@C(void *addr){
    @C a=*(@C*)addr;
    if(!a || --a->refs)return;
    for(size_t i=0;i<a->cap;i++)
        if(a->items[i].state==1)destroy_@C(&a->items[i]);
    deallocate(a);
}
static q_int size_@C(@C a){return a?(q_int)a->len:0;}
static q_int capacity_@C(@C a,int line){return a?(q_int)a->cap:0;}
static bool unique_@C(@C a,int line){return a && a->refs==1;}
static q_int used_@C(@C a,int line){return a?(q_int)a->used:0;}
static void allocate_@C(@C *slot,q_int cap,q_int source,int line){
    if(*slot || cap<=0 || (cap&(cap-1)) ||
       (uint64_t)cap>(PTRDIFF_MAX-sizeof(**slot))/sizeof(entry_@C))
        fail(source,"map too large");
    @C a=allocate(1,sizeof(*a)+cap*sizeof(entry_@C),source);
    a->refs=1; a->cap=cap;
    *slot=a;
}
static q_int bucket_@C(@C a,@K key,int line){
    if(!a)fail(line,"empty map storage");
    return hash_@K(key)&(a->cap-1);
}
static entry_@C *slot_@C(@C a,q_int i,int line){
    checked_index(i,capacity_@C(a,line),line);
    return &a->items[i];
}
static q_int state_@C(@C a,q_int i,int line){return slot_@C(a,i,line)->state;}
static entry_@C *live_@C(@C a,q_int i,int line){
    entry_@C *e=slot_@C(a,i,line);
    if(e->state!=1)fail(line,"empty map slot");
    return e;
}
static @K key_@C(@C a,q_int i,int line){return live_@C(a,i,line)->key;}
static @V value_@C(@C a,q_int i,int line){return live_@C(a,i,line)->value;}
static void store_@C(@C *slot,q_int i,@K k,@V v,int line){
    @C a=*slot;
    if(!unique_@C(a,line))fail(line,"shared map write");
    entry_@C *e=slot_@C(a,i,line);
    v=keep_@V(v);
    if(e->state==1)drop_@V(&e->value);
    else{
        if(!e->state)a->used++;
        e->key=keep_@K(k);
        e->state=1;
        a->len++;
    }
    e->value=v;
}
static void erase_@C(@C *slot,q_int i,int line){
    @C a=*slot;
    if(!unique_@C(a,line))fail(line,"shared map write");
    destroy_@C(live_@C(a,i,line));
    a->len--;
}
static void clear_@C(@C *slot,int line){drop_@C(slot); *slot=NULL;}
static q_int require_@C(@C a,q_int i,q_int source,int line){
    if(i<0 || state_@C(a,i,line)!=1)fail(source,"missing map key");
    return i;
}
