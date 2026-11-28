package ociresources

// volumeDataWarning is the sentence the confirmation of `P` on Volumes adds for every
// volume list: a removed volume takes its data with it (OC-28, DEVDESK-826).
const volumeDataWarning = "Their data cannot be recovered."

// anonymousVolumeNameLen is the length of the name an engine gives an anonymous volume.
const anonymousVolumeNameLen = 64

// anonymousVolumeShown is how many leading digits of an anonymous name the
// confirmation draws.
const anonymousVolumeShown = 12

// anonymousVolume reports whether name is the name an engine gives an anonymous volume:
// exactly 64 lowercase hexadecimal digits (OC-28, DEVDESK-826).
func anonymousVolume(name string) bool {
	if len(name) != anonymousVolumeNameLen {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// volumePreviewLabel is how the confirmation of `P` on Volumes draws a volume: its
// name, or for an anonymous one its first 12 digits, an ellipsis and `(anonymous)`.
// Only the display: the full name is what `volume rm` receives.
func volumePreviewLabel(name string) string {
	if !anonymousVolume(name) {
		return name
	}
	return name[:anonymousVolumeShown] + "… (anonymous)"
}
