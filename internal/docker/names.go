package docker

import "log"

// ImageIndex maps every key an image scan can be cached under (a tag, `<none>`, a short ID) to the
// IDs of the local images that key names. A tag names one image; `<none>` is shared by every
// untagged image, so it may name several.
type ImageIndex map[string][]string

// add records that key names the image id, once.
func (x ImageIndex) add(key, id string) {
	for _, have := range x[key] {
		if have == id {
			return
		}
	}
	x[key] = append(x[key], id)
}

// ImageNames names the images present on this machine, by name and by short ID, with the IDs each
// key names, and says whether it could find out.
//
// The second return is the whole point. "Docker is not running" and "the image
// is gone" are the same silence from a caller's side, and reading the first as
// the second would empty every cache reader of its images the moment the daemon
// stops. A failed enumeration keeps everything instead: showing a target that no
// longer exists is a stale row, hiding one that does is a lie.
//
// It is a **var**, and that is the test seam three packages were each declaring
// for themselves. A test cannot pull an image, so without it a reconciliation
// could only be asserted by checking that a fixture happens to be absent — which
// it would pass for the wrong reason. Production never reassigns it.
var ImageNames = func() (ImageIndex, bool) {
	list, err := ListImages()
	if err != nil {
		log.Printf("INFO [docker] image list unavailable, keeping every cached image: %v", err)
		return nil, false
	}
	names := make(ImageIndex, len(list))
	for _, img := range list {
		names.add(img.Name(), img.ID)
		// A scan cached under the short ID of its image (a scan a container asked for, OC-46) is
		// not a stale entry while that image is here, whatever tag it carries or lost.
		if short := ShortImageID(img.ID); short != "" {
			names.add(short, img.ID)
		}
	}
	return names, true
}
