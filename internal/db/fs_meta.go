package db

import (
	"errors"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/OpenListTeam/OpenList/v4/internal/model"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

//////////////////////////////////////////////////////
// ERRORS
//////////////////////////////////////////////////////

var (
	ErrNotFound    = errors.New("not found")
	ErrInvalidPath = errors.New("invalid path")
	ErrInvalidMove = errors.New("invalid move")
)

type NodeType uint8

const (
	TypeDir  NodeType = 1
	TypeFile NodeType = 2
)

//////////////////////////////////////////////////////
// DB MODEL
//////////////////////////////////////////////////////

type FSNode struct {
	ID        int64  `gorm:"primaryKey"`
	StorageID uint   `gorm:"uniqueIndex:idx_storage_parent_name;index:idx_storage_type"`
	ParentID  int64  `gorm:"uniqueIndex:idx_storage_parent_name"`
	Name      string `gorm:"uniqueIndex:idx_storage_parent_name"`
	RemoteID  string

	Type NodeType `gorm:"index:idx_storage_type"`

	CreateTime int64
	ModTime    int64
	Size       int64
}

//////////////////////////////////////////////////////
// DBFS
//////////////////////////////////////////////////////

type DBFS struct {
	db *gorm.DB

	mu sync.RWMutex

	storageID uint

	children map[int64]map[string]int64
}

//////////////////////////////////////////////////////
// OPEN
//////////////////////////////////////////////////////

func OpenFS(storageID uint) (*DBFS, error) {
	fs := &DBFS{
		db:        db,
		storageID: storageID,
	}

	if err := fs.db.AutoMigrate(&FSNode{}); err != nil {
		return nil, err
	}

	if err := fs.loadDirs(); err != nil {
		return nil, err
	}

	return fs, nil
}

//////////////////////////////////////////////////////
// LOAD (ONLY ONCE)
//////////////////////////////////////////////////////

func (fs *DBFS) loadDirs() error {
	var nodes []FSNode
	if err := fs.db.
		Where("storage_id = ?", fs.storageID).
		Where("type = ?", TypeDir).
		Find(&nodes).Error; err != nil {
		return err
	}

	fs.mu.Lock()
	defer fs.mu.Unlock()

	fs.children = make(map[int64]map[string]int64)

	for _, n := range nodes {
		if fs.children[n.ParentID] == nil {
			fs.children[n.ParentID] = make(map[string]int64)
		}

		fs.children[n.ParentID][n.Name] = n.ID
	}

	return nil
}

//////////////////////////////////////////////////////
// RESOLVE DIR (CACHE ONLY)
//////////////////////////////////////////////////////

func (fs *DBFS) resolveDir(p string) (int64, error) {
	parts := strings.Split(p, "/")

	fs.mu.RLock()
	defer fs.mu.RUnlock()

	cur := int64(0)

	for _, name := range parts {
		if name == "" {
			continue
		}
		m := fs.children[cur]
		if m == nil {
			log.Errorf("%v: dir %v not found under parent id %v", p, name, cur)
			return 0, ErrNotFound
		}

		nextID, exists := m[name]
		if !exists {
			log.Errorf("%v: dir %v not found under parent id %v", p, name, cur)
			return 0, ErrNotFound
		}

		cur = nextID
	}

	return cur, nil
}

//////////////////////////////////////////////////////
// RESOLVE ANY
//////////////////////////////////////////////////////

func (fs *DBFS) resolveAny(p string) (*FSNode, error) {
	if p == "/" {
		return &FSNode{ID: 0, Name: "/", Type: TypeDir}, nil
	}

	parent, name := path.Split(p)

	parentID, err := fs.resolveDir(parent)
	if err != nil {
		return nil, err
	}

	var node FSNode
	err = fs.db.
		Where("storage_id = ? AND parent_id = ? AND name = ?", fs.storageID, parentID, name).
		First(&node).Error

	if err != nil {
		return nil, err
	}

	return &node, nil
}

//////////////////////////////////////////////////////
// CACHE HELPERS
//////////////////////////////////////////////////////

func (fs *DBFS) addDirCache(n *FSNode) {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	if fs.children[n.ParentID] == nil {
		fs.children[n.ParentID] = make(map[string]int64)
	}

	fs.children[n.ParentID][n.Name] = n.ID
}

func (fs *DBFS) rebuildCache() error {
	return fs.loadDirs()
}

//////////////////////////////////////////////////////
// MKDIR
//////////////////////////////////////////////////////

func (fs *DBFS) Mkdir(parentDir, name, remoteID string) error {
	parentID, err := fs.resolveDir(parentDir)
	if err != nil {
		return err
	}

	now := time.Now().Unix()

	n := &FSNode{
		StorageID:  fs.storageID,
		ParentID:   parentID,
		Name:       name,
		Type:       TypeDir,
		CreateTime: now,
		ModTime:    now,
		RemoteID:   remoteID,
	}

	if err := fs.db.Create(n).Error; err != nil {
		return err
	}

	fs.addDirCache(n)
	return nil
}

//////////////////////////////////////////////////////
// CREATE FILE
//////////////////////////////////////////////////////

func (fs *DBFS) CreateFile(parentDir, name, remoteID string, modTime, size int64) error {
	parentID, err := fs.resolveDir(parentDir)
	if err != nil {
		return err
	}

	now := time.Now().Unix()

	n := &FSNode{
		StorageID:  fs.storageID,
		ParentID:   parentID,
		Name:       name,
		Type:       TypeFile,
		CreateTime: now,
		ModTime:    modTime,
		Size:       size,
		RemoteID:   remoteID,
	}

	return fs.db.Create(n).Error
}

//////////////////////////////////////////////////////
// LIST
//////////////////////////////////////////////////////

func (fs *DBFS) List(dir string) ([]FSNode, error) {
	parentID, err := fs.resolveDir(dir)
	if err != nil {
		return nil, err
	}

	var nodes []FSNode
	err = fs.db.
		Where("storage_id = ? AND parent_id = ?", fs.storageID, parentID).
		Order("type ASC, name DESC").
		Find(&nodes).Error

	return nodes, err
}

// ////////////////////////////////////////////////////
// RENAME
// ////////////////////////////////////////////////////
func (fs *DBFS) Rename(src, newName string) error {
	srcNode, err := fs.resolveAny(src)
	if err != nil {
		return err
	}
	if err := fs.db.Model(&FSNode{}).
		Where("id = ?", srcNode.ID).
		Updates(map[string]any{
			"name": newName,
		}).Error; err != nil {
		return err
	}

	// cache update (only if directory)
	if srcNode.Type == TypeDir {
		return fs.rebuildCache()
	}
	return nil
}

//////////////////////////////////////////////////////
// MOVE
//////////////////////////////////////////////////////

func (fs *DBFS) Move(src, dst string) error {
	srcNode, err := fs.resolveAny(src)
	if err != nil {
		return err
	}

	dstDirID, err := fs.resolveDir(dst)
	if err != nil {
		return err
	}

	if srcNode.ID == dstDirID {
		return ErrInvalidMove
	}

	if err := fs.db.Model(&FSNode{}).
		Where("id = ?", srcNode.ID).
		Updates(map[string]any{
			"parent_id": dstDirID,
		}).Error; err != nil {
		return err
	}

	// cache update (only if directory)
	if srcNode.Type == TypeDir {
		return fs.rebuildCache()
	}

	return nil
}

//////////////////////////////////////////////////////
// REMOVE
//////////////////////////////////////////////////////

func (fs *DBFS) Remove(p string) error {
	n, err := fs.resolveAny(p)
	if err != nil {
		return err
	}

	if n.Type == TypeFile {
		return fs.db.Delete(&FSNode{}, n.ID).Error
	}

	sql := `
	WITH RECURSIVE subtree(id, storage_id) AS (
		SELECT id, storage_id FROM x_fs_nodes WHERE id = ?
		UNION ALL
		SELECT n.id, n.storage_id FROM x_fs_nodes n
		JOIN subtree s ON n.storage_id = s.storage_id AND n.parent_id = s.id
	)
	DELETE FROM x_fs_nodes WHERE id IN (SELECT id FROM subtree);`

	if err := fs.db.Exec(sql, n.ID).Error; err != nil {
		return err
	}

	if n.Type == TypeDir {
		return fs.rebuildCache()
	}
	return nil
}

//////////////////////////////////////////////////////
// COPY FILE
//////////////////////////////////////////////////////

func (fs *DBFS) Copy(src, dst string) error {
	srcNode, err := fs.resolveAny(src)
	if err != nil {
		return err
	}

	dstParentID, err := fs.resolveDir(dst)
	if err != nil {
		return err
	}

	if srcNode.Type == TypeFile {
		return fs.db.Create(fs.copyNode(srcNode, dstParentID)).Error
	}

	if err := fs.db.Transaction(func(tx *gorm.DB) error {
		nodes, err := fs.loadSubtree(tx, srcNode.ID)
		if err != nil {
			return err
		}

		return fs.cloneTree(tx, nodes, dstParentID)
	}); err != nil {
		return err
	}

	if srcNode.Type == TypeDir {
		return fs.rebuildCache()
	}
	return nil
}

func (fs *DBFS) loadSubtree(tx *gorm.DB, rootID int64) ([]FSNode, error) {
	var nodes []FSNode

	err := tx.Raw(`
		WITH RECURSIVE subtree AS (
			SELECT id, parent_id, name, type, mod_time, size, 0 AS depth
			FROM x_fs_nodes
			WHERE id = ?

			UNION ALL

			SELECT n.id, n.parent_id, n.name, n.type, n.mod_time, n.size, s.depth + 1
			FROM x_fs_nodes n
			JOIN subtree s ON n.storage_id = s.storage_id AND n.parent_id = s.id
		)
		SELECT * FROM subtree order by depth ASC, id ASC;
	`, rootID).Scan(&nodes).Error

	return nodes, err
}

func (fs *DBFS) copyNode(n *FSNode, parentID int64) FSNode {
	return FSNode{
		StorageID:  fs.storageID,
		ParentID:   parentID,
		Name:       n.Name,
		Type:       n.Type,
		CreateTime: time.Now().Unix(),
		ModTime:    n.ModTime,
		Size:       n.Size,
	}
}

func (fs *DBFS) cloneTree(tx *gorm.DB, nodes []FSNode, dstParentID int64) error {
	if len(nodes) == 0 {
		return nil
	}

	idMap := make(map[int64]int64, len(nodes))

	// root
	root := nodes[0]

	rootCopy := fs.copyNode(&root, dstParentID)

	if err := tx.Create(&rootCopy).Error; err != nil {
		return err
	}

	idMap[root.ID] = rootCopy.ID

	// children
	for i := 1; i < len(nodes); i++ {
		n := nodes[i]

		newParentID := idMap[n.ParentID]

		newNode := fs.copyNode(&n, newParentID)

		if err := tx.Create(&newNode).Error; err != nil {
			return err
		}

		idMap[n.ID] = newNode.ID
	}

	return nil
}

//////////////////////////////////////////////////////
// SYNC (SIMPLE + SAFE)
//////////////////////////////////////////////////////

func (fs *DBFS) Sync(folder string, nodes []model.Obj) error {
	parentID, err := fs.resolveDir(folder)
	if err != nil {
		return err
	}

	var cur []FSNode
	if err := fs.db.
		Where("storage_id = ? AND parent_id = ?", fs.storageID, parentID).
		Find(&cur).Error; err != nil {
		return err
	}

	curMap := map[string]*FSNode{}
	for _, n := range cur {
		curMap[n.Name] = &n
	}

	inMap := map[string]model.Obj{}
	for _, n := range nodes {
		inMap[n.GetName()] = n
	}

	if err := fs.db.Transaction(func(tx *gorm.DB) error {
		// delete
		for name, old := range curMap {
			if node, ok := inMap[name]; !ok {
				if err := tx.Delete(&FSNode{}, old.ID).Error; err != nil {
					return err
				}
			} else if old.RemoteID != node.GetID() {
				tx.Model(&FSNode{}).
					Where("id = ?", old.ID).
					Updates(map[string]any{
						"remote_id": node.GetID(),
					})
			}
		}

		// add
		for name, n := range inMap {
			if _, ok := curMap[name]; ok {
				continue
			}

			node := &FSNode{
				StorageID:  fs.storageID,
				Name:       n.GetName(),
				ParentID:   parentID,
				CreateTime: n.CreateTime().Unix(),
				ModTime:    n.ModTime().Unix(),
				Type:       TypeFile,
				Size:       n.GetSize(),
				RemoteID:   n.GetID(),
			}
			if n.IsDir() {
				node.Type = TypeDir
			}

			if err := tx.Create(node).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}

	return fs.rebuildCache()
}

func (fs *DBFS) MigrateFs(id uint, prefix string) error {
	rows, err := fs.db.
		Model(&model.FileMeta{}).
		Where("storage = ?", id).
		Select("path", "mod_time").
		Rows()
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var m model.FileMeta

		if err := fs.db.ScanRows(rows, &m); err != nil {
			return err
		}

		actualPath := path.Join(prefix, m.Path) + ".bin"
		if err := fs.UpdateModTime(actualPath, m.ModTime); err != nil {
			log.Errorf("update mod time for %v failed, err:%v", actualPath, err)
		}
	}

	return rows.Err()
}

//////////////////////////////////////////////////////
// PUBLIC WRAPPERS
//////////////////////////////////////////////////////

// GetObject resolves any path and returns the node (file or directory)
func (fs *DBFS) GetObject(p string) (*FSNode, error) {
	return fs.resolveAny(p)
}

func (fs *DBFS) UpdateModTime(p string, modTime int64) error {
	node, err := fs.resolveAny(p)
	if err != nil {
		return err
	}

	return fs.db.Model(&FSNode{}).
		Where("id = ?", node.ID).
		Where("mod_time != ?", modTime).
		Update("mod_time", modTime).Error
}
