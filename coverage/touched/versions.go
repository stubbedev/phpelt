package touched

import "github.com/stubbedev/phpkit/changes"

// Between is a change of which the text of each file before and after is known, but for those that are no text.
func Between(versions []changes.File, opaque []string) Set {
	set := Set{Versions: versions, Files: make([]File, 0, len(versions)+len(opaque))}
	for _, v := range versions {
		f := File{Extent: Whole, Gone: v.After == nil}
		if v.Before != nil {
			f.Path, f.Was = v.Before.Path, v.Before.Path
		}
		if v.After != nil {
			f.Path = v.After.Path
		}
		set.Files = append(set.Files, f)
	}
	for _, path := range opaque {
		set.Files = append(set.Files, File{Path: path, Was: path, Extent: Opaque})
	}
	return set
}
