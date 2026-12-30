module github.com/david/hark/hark-worktree

go 1.27

toolchain go1.27.4

replace (
	github.com/david/hark/hark-api => ../hark-api
	github.com/david/hark/hark-client => ../hark-client
)

require (
	github.com/david/hark/hark-api v0.0.0
	github.com/david/hark/hark-client v0.0.0
	github.com/rogpeppe/go-internal v1.15.0
)

require (
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/tools v0.52.0 // indirect
)
