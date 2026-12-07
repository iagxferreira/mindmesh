module mindmesh.local/cli

go 1.27.2

require (
	golang.org/x/term v0.48.0
	mindmesh.local/shared v0.0.0
)

require golang.org/x/sys v0.50.0 // indirect

replace mindmesh.local/shared => ../../packages/go
