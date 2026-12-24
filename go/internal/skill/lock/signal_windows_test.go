package lock

import "os"

// The interop test skips on Windows; these only let it compile.
var stopSignal, contSignal os.Signal = os.Kill, os.Kill
