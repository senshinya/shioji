package worker

import "syscall"

func fileChangeTime(st *syscall.Stat_t) syscall.Timespec { return st.Ctimespec }
