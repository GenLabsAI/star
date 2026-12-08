Never run `go test ./...` here: the Go linker starts one
process per package, about 1 GB each, and it freezes the box.
Run one package at a time with -count=1, which CI uses too,
so a cached pass never hides a failure.
