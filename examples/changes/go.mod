module github.com/aoiflux/libvhdi/examples/changes

go 1.25.5

require (
	github.com/aoiflux/libvhdi v0.5.0
	github.com/aoiflux/libvhdi/change v0.5.0
)

require (
	github.com/aoiflux/libext v0.5.1 // indirect
	github.com/aoiflux/libfat v0.4.0 // indirect
	github.com/aoiflux/libhfs v0.4.1 // indirect
	github.com/aoiflux/libntfs v0.4.0 // indirect
	github.com/aoiflux/libtable v0.2.4 // indirect
	github.com/aoiflux/libxfat v1.5.0 // indirect
	github.com/aoiflux/libxfs v0.5.0 // indirect
)

replace github.com/aoiflux/libvhdi => ../..

replace github.com/aoiflux/libvhdi/change => ../../change
