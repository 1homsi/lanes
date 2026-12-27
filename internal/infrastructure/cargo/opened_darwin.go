package cargo

import (
	"syscall"
	"time"
)

func opened(st *syscall.Stat_t) time.Time { return time.Unix(st.Atimespec.Unix()) }
