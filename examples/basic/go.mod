module example

go 1.26.3

require github.com/JaimeMaertz/gpib v0.1.1

require github.com/ebitengine/purego v0.11.3 // indirect

// The example builds against this repository's own code.
replace github.com/JaimeMaertz/gpib => ../..
