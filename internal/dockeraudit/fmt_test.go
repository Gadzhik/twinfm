package dockeraudit

import "fmt"

func fmtS(f string, a []any) string { return fmt.Sprintf(f, a...) }
