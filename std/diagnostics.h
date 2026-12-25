static int rt_reported_error;
static void internal_diagnostics_report(q_String text,int line){
    rt_reported_error=1;
    fwrite(text.data,1,text.len,stderr);
}
