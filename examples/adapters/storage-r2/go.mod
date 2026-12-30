module github.com/nomadsgalaxy/prusa-connect-storage-r2

go 1.27.5

require (
	github.com/prusa3d/prusa-connect v0.0.0
	github.com/prusa3d/prusa-connect/sdk v0.0.0
)

replace (
	github.com/prusa3d/prusa-connect => ../../..
	github.com/prusa3d/prusa-connect/sdk => ../../../sdk
)
