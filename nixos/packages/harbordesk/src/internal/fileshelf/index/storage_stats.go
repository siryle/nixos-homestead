package index

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"
)

const (
	storageTopDirsLimit  = 20
	storageLargestLimit  = 50
	storageDupGroupLimit = 20
	storageDupSampleMax  = 5
	storageDupMinBytes   = int64(1 << 20) // 1 MiB
)

type StorageKindStat struct {
	Kind  string `json:"kind"`
	Count int64  `json:"count"`
	Bytes int64  `json:"bytes"`
}

type StorageDirStat struct {
	MountID   int64  `json:"mountId"`
	RelPath   string `json:"relPath"`
	Bytes     int64  `json:"bytes"`
	FileCount int64  `json:"fileCount"`
}

type StorageFileStat struct {
	MountID int64  `json:"mountId"`
	RelPath string `json:"relPath"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Size    int64  `json:"size"`
	Mtime   int64  `json:"mtime"`
}

type StorageDupFile struct {
	MountID int64  `json:"mountId"`
	RelPath string `json:"relPath"`
	Name    string `json:"name"`
}

type StorageDupGroup struct {
	Size             int64            `json:"size"`
	Count            int64            `json:"count"`
	ReclaimableBytes int64            `json:"reclaimableBytes"`
	Files            []StorageDupFile `json:"files"`
}

type StorageAnalysis struct {
	MountID             int64             `json:"mountId"`
	IndexedFiles        int64             `json:"indexedFiles"`
	IndexedDirs         int64             `json:"indexedDirs"`
	TotalBytes          int64             `json:"totalBytes"`
	ByKind              []StorageKindStat `json:"byKind"`
	TopDirs             []StorageDirStat  `json:"topDirs"`
	LargestFiles        []StorageFileStat `json:"largestFiles"`
	DuplicateCandidates []StorageDupGroup `json:"duplicateCandidates"`
}

func emptyStorageAnalysis(mountID int64) *StorageAnalysis {
	return &StorageAnalysis{
		MountID:             mountID,
		ByKind:              []StorageKindStat{},
		TopDirs:             []StorageDirStat{},
		LargestFiles:        []StorageFileStat{},
		DuplicateCandidates: []StorageDupGroup{},
	}
}

func buildMountFilter(mountID int64, allowedMounts []int64) (clause string, args []any, empty bool) {
	if mountID > 0 {
		if allowedMounts != nil {
			allowed := false
			for _, id := range allowedMounts {
				if id == mountID {
					allowed = true
					break
				}
			}
			if !allowed {
				return "", nil, true
			}
		}
		return "mount_id = ?", []any{mountID}, false
	}
	if allowedMounts == nil {
		return "", nil, false
	}
	seen := make(map[int64]struct{}, len(allowedMounts))
	placeholders := make([]string, 0, len(allowedMounts))
	args = make([]any, 0, len(allowedMounts))
	for _, id := range allowedMounts {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		placeholders = append(placeholders, "?")
		args = append(args, id)
	}
	if len(args) == 0 {
		return "", nil, true
	}
	return fmt.Sprintf("mount_id IN (%s)", strings.Join(placeholders, ",")), args, false
}

// AnalyzeStorage computes storage breakdown, top directories, largest files,
// and size-collision duplicate candidates directly from search-index.db without
// touching the filesystem.
//
// When mountID > 0, results are strictly filtered to mountID (returning empty if
// not present in allowedMounts). When allowedMounts is nil, access is treated
// as unrestricted (admin).
func (idx *Indexer) AnalyzeStorage(ctx context.Context, mountID int64, allowedMounts []int64) (*StorageAnalysis, error) {
	return idx.AnalyzeStorageWithFilter(ctx, mountID, allowedMounts, nil)
}

// AnalyzeStorageWithFilter runs AnalyzeStorage while enforcing an optional per-entry
// visibility predicate (used for non-admin subtree permission rules).
func (idx *Indexer) AnalyzeStorageWithFilter(ctx context.Context, mountID int64, allowedMounts []int64, visible func(mountID int64, relPath string) bool) (*StorageAnalysis, error) {
	res := emptyStorageAnalysis(mountID)
	if idx == nil || idx.searchDB == nil || idx.searchDB.Reader() == nil {
		return res, nil
	}

	filterClause, filterArgs, empty := buildMountFilter(mountID, allowedMounts)
	if empty {
		return res, nil
	}

	reader := idx.searchDB.Reader()

	// 1. Single streaming pass for totals, category stats, and top-level / 2nd-level dir sums.
	// When visible != nil, also compute largest files & duplicate candidates in the same pass
	// so denied subtrees never leak via secondary SQL queries.
	scanSQL := "SELECT mount_id, rel_path, name, kind, size, mtime, is_dir FROM file_entries"
	if filterClause != "" {
		scanSQL += " WHERE " + filterClause
	}
	rows, err := reader.QueryContext(ctx, scanSQL, filterArgs...)
	if err != nil {
		return nil, err
	}

	type dirKey struct {
		mountID int64
		relPath string
	}
	kindTotals := make(map[string]*StorageKindStat)
	dirTotals := make(map[dirKey]*StorageDirStat)
	var filteredLargest []StorageFileStat
	var filteredDupCounts map[int64]int64
	var filteredDupSamples map[int64][]StorageDupFile
	if visible != nil {
		filteredDupCounts = make(map[int64]int64)
		filteredDupSamples = make(map[int64][]StorageDupFile)
	}

	for rows.Next() {
		var rowMountID, size, mtime int64
		var relPath, name, kind string
		var isDir int
		if err := rows.Scan(&rowMountID, &relPath, &name, &kind, &size, &mtime, &isDir); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if visible != nil && !visible(rowMountID, relPath) {
			continue
		}
		if isDir == 1 {
			res.IndexedDirs++
			continue
		}
		res.IndexedFiles++
		if size < 0 {
			size = 0
		}
		res.TotalBytes += size

		if kind == "" {
			kind = "file"
		}
		ks, ok := kindTotals[kind]
		if !ok {
			ks = &StorageKindStat{Kind: kind}
			kindTotals[kind] = ks
		}
		ks.Count++
		ks.Bytes += size

		cleanRel := strings.Trim(strings.ReplaceAll(relPath, "\\", "/"), "/")
		dir := path.Dir(cleanRel)
		if dir != "." && dir != "" {
			first, rest, hasSecond := strings.Cut(dir, "/")
			if first != "" {
				k1 := dirKey{mountID: rowMountID, relPath: first}
				d1, ok := dirTotals[k1]
				if !ok {
					d1 = &StorageDirStat{MountID: rowMountID, RelPath: first}
					dirTotals[k1] = d1
				}
				d1.Bytes += size
				d1.FileCount++

				if hasSecond {
					second, _, _ := strings.Cut(rest, "/")
					if second != "" {
						rel2 := first + "/" + second
						k2 := dirKey{mountID: rowMountID, relPath: rel2}
						d2, ok := dirTotals[k2]
						if !ok {
							d2 = &StorageDirStat{MountID: rowMountID, RelPath: rel2}
							dirTotals[k2] = d2
						}
						d2.Bytes += size
						d2.FileCount++
					}
				}
			}
		}

		if visible != nil {
			item := StorageFileStat{
				MountID: rowMountID,
				RelPath: relPath,
				Name:    name,
				Kind:    kind,
				Size:    size,
				Mtime:   mtime,
			}
			if len(filteredLargest) < storageLargestLimit {
				filteredLargest = append(filteredLargest, item)
			} else {
				minIdx := 0
				for i := 1; i < len(filteredLargest); i++ {
					if filteredLargest[i].Size < filteredLargest[minIdx].Size {
						minIdx = i
					}
				}
				if item.Size > filteredLargest[minIdx].Size {
					filteredLargest[minIdx] = item
				}
			}
			if size >= storageDupMinBytes {
				filteredDupCounts[size]++
				if len(filteredDupSamples[size]) < storageDupSampleMax {
					filteredDupSamples[size] = append(filteredDupSamples[size], StorageDupFile{
						MountID: rowMountID,
						RelPath: relPath,
						Name:    name,
					})
				}
			}
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()

	for _, ks := range kindTotals {
		res.ByKind = append(res.ByKind, *ks)
	}
	sort.Slice(res.ByKind, func(i, j int) bool {
		if res.ByKind[i].Bytes != res.ByKind[j].Bytes {
			return res.ByKind[i].Bytes > res.ByKind[j].Bytes
		}
		if res.ByKind[i].Count != res.ByKind[j].Count {
			return res.ByKind[i].Count > res.ByKind[j].Count
		}
		return res.ByKind[i].Kind < res.ByKind[j].Kind
	})

	for _, ds := range dirTotals {
		res.TopDirs = append(res.TopDirs, *ds)
	}
	sort.Slice(res.TopDirs, func(i, j int) bool {
		if res.TopDirs[i].Bytes != res.TopDirs[j].Bytes {
			return res.TopDirs[i].Bytes > res.TopDirs[j].Bytes
		}
		if res.TopDirs[i].FileCount != res.TopDirs[j].FileCount {
			return res.TopDirs[i].FileCount > res.TopDirs[j].FileCount
		}
		if res.TopDirs[i].MountID != res.TopDirs[j].MountID {
			return res.TopDirs[i].MountID < res.TopDirs[j].MountID
		}
		return res.TopDirs[i].RelPath < res.TopDirs[j].RelPath
	})
	if len(res.TopDirs) > storageTopDirsLimit {
		res.TopDirs = res.TopDirs[:storageTopDirsLimit]
	}

	if visible != nil {
		sort.Slice(filteredLargest, func(i, j int) bool {
			if filteredLargest[i].Size != filteredLargest[j].Size {
				return filteredLargest[i].Size > filteredLargest[j].Size
			}
			if filteredLargest[i].Mtime != filteredLargest[j].Mtime {
				return filteredLargest[i].Mtime > filteredLargest[j].Mtime
			}
			if filteredLargest[i].MountID != filteredLargest[j].MountID {
				return filteredLargest[i].MountID < filteredLargest[j].MountID
			}
			return filteredLargest[i].RelPath < filteredLargest[j].RelPath
		})
		if len(filteredLargest) > storageLargestLimit {
			filteredLargest = filteredLargest[:storageLargestLimit]
		}
		res.LargestFiles = filteredLargest

		for sz, cnt := range filteredDupCounts {
			if cnt <= 1 {
				continue
			}
			files := filteredDupSamples[sz]
			sort.Slice(files, func(i, j int) bool {
				if files[i].MountID != files[j].MountID {
					return files[i].MountID < files[j].MountID
				}
				return files[i].RelPath < files[j].RelPath
			})
			res.DuplicateCandidates = append(res.DuplicateCandidates, StorageDupGroup{
				Size:             sz,
				Count:            cnt,
				ReclaimableBytes: sz * (cnt - 1),
				Files:            files,
			})
		}
		sort.Slice(res.DuplicateCandidates, func(i, j int) bool {
			if res.DuplicateCandidates[i].ReclaimableBytes != res.DuplicateCandidates[j].ReclaimableBytes {
				return res.DuplicateCandidates[i].ReclaimableBytes > res.DuplicateCandidates[j].ReclaimableBytes
			}
			return res.DuplicateCandidates[i].Size > res.DuplicateCandidates[j].Size
		})
		if len(res.DuplicateCandidates) > storageDupGroupLimit {
			res.DuplicateCandidates = res.DuplicateCandidates[:storageDupGroupLimit]
		}
		return res, nil
	}

	// 2. Top 50 largest files.
	largestSQL := "SELECT mount_id, rel_path, name, kind, size, mtime FROM file_entries WHERE is_dir = 0"
	if filterClause != "" {
		largestSQL += " AND " + filterClause
	}
	largestSQL += fmt.Sprintf(" ORDER BY size DESC, mtime DESC, id DESC LIMIT %d", storageLargestLimit)
	lRows, err := reader.QueryContext(ctx, largestSQL, filterArgs...)
	if err != nil {
		return nil, err
	}
	for lRows.Next() {
		var f StorageFileStat
		if err := lRows.Scan(&f.MountID, &f.RelPath, &f.Name, &f.Kind, &f.Size, &f.Mtime); err != nil {
			_ = lRows.Close()
			return nil, err
		}
		res.LargestFiles = append(res.LargestFiles, f)
	}
	if err := lRows.Err(); err != nil {
		_ = lRows.Close()
		return nil, err
	}
	_ = lRows.Close()

	// 3. Top 20 duplicate-size candidate groups (>= 1 MiB, count > 1).
	dupSQL := "SELECT size, COUNT(*) AS cnt FROM file_entries WHERE is_dir = 0 AND size >= ?"
	dupArgs := make([]any, 0, len(filterArgs)+1)
	dupArgs = append(dupArgs, storageDupMinBytes)
	if filterClause != "" {
		dupSQL += " AND " + filterClause
		dupArgs = append(dupArgs, filterArgs...)
	}
	dupSQL += fmt.Sprintf(" GROUP BY size HAVING COUNT(*) > 1 ORDER BY size * (COUNT(*) - 1) DESC, size DESC LIMIT %d", storageDupGroupLimit)
	dRows, err := reader.QueryContext(ctx, dupSQL, dupArgs...)
	if err != nil {
		return nil, err
	}
	for dRows.Next() {
		var g StorageDupGroup
		if err := dRows.Scan(&g.Size, &g.Count); err != nil {
			_ = dRows.Close()
			return nil, err
		}
		g.ReclaimableBytes = g.Size * (g.Count - 1)
		g.Files = []StorageDupFile{}
		res.DuplicateCandidates = append(res.DuplicateCandidates, g)
	}
	if err := dRows.Err(); err != nil {
		_ = dRows.Close()
		return nil, err
	}
	_ = dRows.Close()

	sampleSQL := "SELECT mount_id, rel_path, name FROM file_entries WHERE is_dir = 0 AND size = ?"
	if filterClause != "" {
		sampleSQL += " AND " + filterClause
	}
	sampleSQL += fmt.Sprintf(" ORDER BY mount_id ASC, rel_path ASC LIMIT %d", storageDupSampleMax)

	for i := range res.DuplicateCandidates {
		sArgs := make([]any, 0, len(filterArgs)+1)
		sArgs = append(sArgs, res.DuplicateCandidates[i].Size)
		sArgs = append(sArgs, filterArgs...)
		sRows, err := reader.QueryContext(ctx, sampleSQL, sArgs...)
		if err != nil {
			return nil, err
		}
		for sRows.Next() {
			var df StorageDupFile
			if err := sRows.Scan(&df.MountID, &df.RelPath, &df.Name); err != nil {
				_ = sRows.Close()
				return nil, err
			}
			res.DuplicateCandidates[i].Files = append(res.DuplicateCandidates[i].Files, df)
		}
		if err := sRows.Err(); err != nil {
			_ = sRows.Close()
			return nil, err
		}
		_ = sRows.Close()
	}

	return res, nil
}
