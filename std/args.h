static int rt_argc;
static char **rt_argv;

static q_int fn_argCount(int line){
    return rt_argc;
}
static q_String fn_arg(q_int index,int line){
    if(index<0 || index>=rt_argc)fail(line,"argument index out of bounds");
    const char *s=rt_argv[index];
    size_t len=strlen(s);
    if(!valid_utf8((const unsigned char *)s,len))fail(line,"invalid UTF-8");
    return (q_String){s,len,NULL};
}
