// The adapter owns the stream until the synchronous callback returns or fails.
typedef struct {
    FILE *file;
    int status;
#if defined(QIU_MEMORY_TEST) && defined(QIU_INJECT)
    const char *fault;
    size_t calls;
#endif
} file_scope;

#if defined(QIU_MEMORY_TEST) && defined(QIU_INJECT)
static bool io_fault(file_scope *s,const char *name){
    return s->fault && !strcmp(s->fault,name);
}
#endif

static void close_stream(void *ptr){
    file_scope *s=ptr;
    s->status=fclose(s->file);
#ifdef QIU_MEMORY_TEST
    --open_files;
#ifdef QIU_INJECT
    if(io_fault(s,"close"))s->status=-1;
#endif
#endif
}

static bool open_stream(file_scope *s,rt_guard *guard,q_String path,q_int mode,int line){
    const char *modes[]={"rb","wb","ab"};
    if(mode<0 || mode>2)return false;
    char *name=allocate(path.len+1,1,line);
    memcpy(name,path.data,path.len);
    FILE *f=fopen(name,modes[mode]);
    deallocate(name);
    if(!f)return false;
    *s=(file_scope){.file=f};
#ifdef QIU_MEMORY_TEST
    ++open_files;
#ifdef QIU_INJECT
    s->fault=getenv("QIU_IO_FAULT");
#endif
#endif
    protect(guard,s,close_stream);
    return true;
}

#ifdef QIU_FILE_TEXT
static q_int internal_files_withFile(q_String path,q_int mode,q_String text,@Text *result,int line){
    file_scope s;
    rt_guard guard;
    if(!open_stream(&s,&guard,path,mode,line))return -1;
    internal_files_transfer((q_int)(intptr_t)&s,mode,text,result);
    pop_guard();
    return s.status?-2:0;
}
#endif

#ifdef QIU_FILE_BYTES
static q_int internal_files_withBytes(q_String path,q_int mode,rt_bytes dst,rt_bytes src,@Number *result,int line){
    file_scope s;
    rt_guard guard;
    if(!open_stream(&s,&guard,path,mode,line))return -1;
    internal_files_transferBytes((q_int)(intptr_t)&s,mode,dst,src,result);
    pop_guard();
    return s.status?-2:0;
}
#endif

static q_int internal_files_read(q_int handle,rt_bytes buf,q_int offset,int line){
    file_scope *s=(file_scope*)(intptr_t)handle;
    if(offset<0 || offset>=buf.len)return -1;
    size_t count=buf.len-offset;
#if defined(QIU_MEMORY_TEST) && defined(QIU_INJECT)
    if(io_fault(s,"read") && s->calls++)return -1;
    if(io_fault(s,"short") && count>3)count=3;
    if(io_fault(s,"fatal") && s->calls++)fail(line,"injected read failure");
#endif
    size_t n=fread(buf.data+offset,1,count,s->file);
    return ferror(s->file)?-1:(q_int)n;
}

static q_int write_block(q_int handle,const unsigned char *data,size_t len,q_int offset){
    file_scope *s=(file_scope*)(intptr_t)handle;
    if(offset<0 || (uint64_t)offset>=len)return -1;
    size_t count=len-offset;
#if defined(QIU_MEMORY_TEST) && defined(QIU_INJECT)
    if(io_fault(s,"write") && s->calls++)return -1;
    if(io_fault(s,"zero"))return 0;
    if(s->fault && count>3)count=3;
#endif
    size_t n=fwrite(data+offset,1,count,s->file);
    return ferror(s->file)?-1:(q_int)n;
}

static q_int internal_files_write(q_int handle,q_String text,q_int offset,int line){
    return write_block(handle,(const unsigned char *)text.data,text.len,offset);
}
static q_int internal_files_writeBytes(q_int handle,rt_bytes data,q_int offset,int line){
    return write_block(handle,data.data,data.len,offset);
}
