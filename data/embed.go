package data

import _ "embed"

//go:embed startups.json
var StartupsJSON []byte

//go:embed sample_profiles.json
var SampleProfilesJSON []byte
