package main

const runtimeC = `#include <stdint.h>
#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdbool.h>
typedef int64_t q_int;
typedef bool q_bool;
typedef void q_void;
typedef struct {size_t refs; char bytes[];} str_storage;
typedef struct {const char *data; size_t len; str_storage *owner;} q_String;
static void print_int(q_int n){ printf("%" PRId64 "\n", n); }
static void print_bool(q_bool b){ puts(b?"true":"false"); }
static void print_String(q_String s){ fwrite(s.data,1,s.len,stdout); putchar('\n'); }
static bool same(q_String a,q_String b){return a.len==b.len && !memcmp(a.data,b.data,a.len);}
typedef struct {q_int *data; q_int len;} rt_slice;
typedef struct rt_guard {
 struct rt_guard *prev;
 void *ptr;
 size_t *refs;
 void (*drop)(void*);
} rt_guard;
static rt_guard *top;
#ifdef QIU_MEMORY_TEST
static size_t live, allocations, retains, peak, open_files;
#endif
static void push_guard(rt_guard *g, void *ptr, size_t *refs){
 *g=(rt_guard){top,ptr,refs,NULL}; top=g;
}
static void protect(rt_guard *g,void *ptr,void (*drop)(void*)){
 *g=(rt_guard){top,ptr,NULL,drop}; top=g;
}
static void deallocate(void *ptr){
 if(!ptr)return;
#ifdef QIU_MEMORY_TEST
 --live;
#endif
 free(ptr);
}
static void pop_guard(void){
 rt_guard *g=top;
 if(!g)abort();
 top=g->prev;
 if(g->refs && --*g->refs)return;
 if(g->drop)g->drop(g->ptr);
 if(!g->drop || g->refs)deallocate(g->ptr);
}
static void verify_empty(void){
 if(top)abort();
#ifdef QIU_MEMORY_TEST
#ifdef QIU_INJECT
 fprintf(stderr,"allocations=%zu retains=%zu live=%zu peak=%zu\n",allocations,retains,live,peak);
#else
 fprintf(stderr,"allocations=%zu retains=%zu live=%zu\n",allocations,retains,live);
#endif
 if(live || open_files)abort();
#ifdef QIU_EXPECT_PEAK
 if(peak!=QIU_EXPECT_PEAK){fprintf(stderr,"unexpected peak: %zu\n",peak);abort();}
#endif
#endif
}
static _Noreturn void fail(int line,const char *why){
 while(top)pop_guard();
 verify_empty();
 fprintf(stderr,"line %d: %s\n",line,why);exit(1);
}
static void retain(size_t *refs,int line){
 if(*refs==SIZE_MAX)fail(line,"reference count overflow");
 ++*refs;
#ifdef QIU_MEMORY_TEST
 ++retains;
#endif
}
static void *allocate(size_t count,size_t size,int line){
 if(count>PTRDIFF_MAX/size)fail(line,"allocation too large");
#if defined(QIU_MEMORY_TEST) && defined(QIU_INJECT)
 const char *after=getenv("QIU_TEST_LIMIT");
 void *p=after && allocations>=strtoull(after,NULL,10)?NULL:calloc(count,size);
#elif defined(QIU_MEMORY_TEST) && defined(QIU_FAIL_AFTER)
 void *p=allocations>=QIU_FAIL_AFTER?NULL:calloc(count,size);
#else
 void *p=calloc(count,size);
#endif
 if(!p)fail(line,"out of memory");
#ifdef QIU_MEMORY_TEST
 ++live; ++allocations; if(live>peak)peak=live;
#endif
 return p;
}
static rt_slice make_slice(q_int len,int line){
 if(len<0)fail(line,"negative array length");
 if((uint64_t)len>PTRDIFF_MAX/sizeof(q_int))fail(line,"array too large");
 return (rt_slice){len?allocate((size_t)len,sizeof(q_int),line):NULL,len};
}
typedef struct {unsigned char *data; q_int len; str_storage *owner;} rt_bytes;
static rt_bytes make_bytes(q_int len,int line){
 if(len<0)fail(line,"negative array length");
 if(!len)return (rt_bytes){0};
 if((uint64_t)len>PTRDIFF_MAX-sizeof(str_storage))fail(line,"array too large");
 str_storage *owner=allocate(1,sizeof(*owner)+(size_t)len,line);
 owner->refs=1;
 return (rt_bytes){(unsigned char*)owner->bytes,len,owner};
}
// A dynamic byte array owns its current storage, including after a resize.
static void drop_bytes(void *addr){
 rt_bytes *b=addr;
 if(b->owner && !--b->owner->refs)deallocate(b->owner);
}
static void resize_bytes(rt_bytes *b,q_int len,int line){
 if(len==b->len)return;
 rt_bytes next=make_bytes(len,line);
 q_int copy=len<b->len?len:b->len;
 if(copy)memcpy(next.data,b->data,(size_t)copy);
 drop_bytes(b);
 *b=next;
}
static unsigned char checked_byte(q_int n,int line){
 if(n<0 || n>255)fail(line,"byte out of range");
 return (unsigned char)n;
}
static q_int checked_index(q_int i,q_int length,int line){
 if(i<0 || i>=length)fail(line,"array index out of bounds");
 return i;
}
#define CHECKED(name,op) static q_int name(q_int a,q_int b,int line){ \
 q_int r; if(op(a,b,&r))fail(line,"integer overflow");return r; }
CHECKED(add,__builtin_add_overflow)
CHECKED(sub,__builtin_sub_overflow)
CHECKED(mul,__builtin_mul_overflow)
static q_int divide(q_int a,q_int b,int line){
 if(!b)fail(line,"division by zero");
 if(a==INT64_MIN && b==-1)fail(line,"integer overflow");
 return a/b;
}
static q_int rem(q_int a,q_int b,int line){
 if(!b)fail(line,"division by zero");
 return b==-1 ? 0 : a%b;
}
`
