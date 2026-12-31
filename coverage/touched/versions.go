package touched

import "github.com/stubbedev/phpelt/change"

// Of takes a change of which the text of each file before and after is known, but for those that are not read.
func Of(all *change.Change) Set {
	set := Set{Versions: all.Files, Files: make([]File, 0, len(all.Files)+len(all.Unread))}
	for _, v := range all.Files {
		f := File{Extent: Whole, Gone: v.After == nil}
		if v.Before != nil {
			f.Path, f.Was = v.Before.Path, v.Before.Path
		}
		if v.After != nil {
			f.Path = v.After.Path
		}
		set.Files = append(set.Files, f)
	}
	for _, unread := range all.Unread {
		set.Files = append(set.Files, File{Path: unread.Path, Was: unread.Path, Extent: Opaque})
	}
	return set
}
