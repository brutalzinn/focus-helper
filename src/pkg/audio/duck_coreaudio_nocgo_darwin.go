//go:build darwin && !cgo

package audio

func coreAudioScalarToDB(float32) (float32, bool) { return 0, false }
func coreAudioDBToScalar(float32) (float32, bool) { return 0, false }
