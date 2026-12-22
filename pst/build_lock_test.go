package pst_test

import "runtime"

// runtimeLocks reports whether this system has locks a reader sees.
var runtimeLocks = runtime.GOOS == "linux" || runtime.GOOS == "darwin" || runtime.GOOS == "windows"
