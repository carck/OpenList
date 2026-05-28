package fs_meta

import (
	"context"
	"fmt"
	"net/http"
	stdpath "path"
	"strconv"
	"time"

	"github.com/OpenListTeam/OpenList/v4/internal/conf"
	"github.com/OpenListTeam/OpenList/v4/internal/db"
	"github.com/OpenListTeam/OpenList/v4/internal/driver"
	"github.com/OpenListTeam/OpenList/v4/internal/errs"
	"github.com/OpenListTeam/OpenList/v4/internal/model"
	"github.com/OpenListTeam/OpenList/v4/internal/op"
)

type FsMeta struct {
	model.Storage
	Addition
	fs  *db.DBFS
	ref *storageProxy
}

func (d *FsMeta) Config() driver.Config {
	return config
}

func (d *FsMeta) GetAddition() driver.Additional {
	return &d.Addition
}

func (d *FsMeta) Init(ctx context.Context) error {
	if d.ref == nil {
		return fmt.Errorf("reference storage not initialized")
	}

	fs, err := db.OpenFS(d.Storage.ID)
	d.fs = fs
	return err
}

func (d *FsMeta) InitReference(storage driver.Driver) error {
	d.ref = &storageProxy{storage: storage}
	return nil
}

func (d *FsMeta) Drop(ctx context.Context) error {
	return nil
}

func extractMtime(ctx context.Context, fallback time.Time) time.Time {
	if header, ok := ctx.Value(conf.RequestHeaderKey).(http.Header); ok {
		if v := header.Get("X-OC-Mtime"); v != "" {
			if ts, err := strconv.ParseInt(v, 10, 64); err == nil {
				return time.Unix(ts, 0)
			}
		}
		if v := header.Get("X-Rclone-Mtime"); v != "" {
			if ts, err := strconv.ParseInt(v, 10, 64); err == nil {
				return time.Unix(ts, 0)
			}
		}
	}
	return fallback
}

func (d *FsMeta) GetRoot(ctx context.Context) (model.Obj, error) {
	return d.ref.GetRoot(ctx)
}

func (d *FsMeta) Get(ctx context.Context, path string) (model.Obj, error) {
	// Try to get from FS cache first
	if node, err := d.fs.GetObject(path); err == nil {
		obj := &model.Object{
			ID:       node.RemoteID,
			Path:     path,
			Name:     node.Name,
			Size:     node.Size,
			Modified: time.Unix(node.ModTime, 0),
			Ctime:    time.Unix(node.CreateTime, 0),
			IsFolder: node.Type == db.TypeDir,
		}
		return obj, nil
	}

	// Fallback to remote storage
	remoteObj, err := d.ref.Get(ctx, path)
	if err != nil {
		return nil, err
	}

	obj := &model.Object{
		ID:       remoteObj.GetID(),
		Path:     path,
		Name:     remoteObj.GetName(),
		Size:     remoteObj.GetSize(),
		Modified: remoteObj.ModTime(),
		Ctime:    remoteObj.CreateTime(),
		IsFolder: remoteObj.IsDir(),
		HashInfo: remoteObj.GetHash(),
		Mask:     model.GetObjMask(remoteObj),
	}

	return obj, nil
}

func (d *FsMeta) List(ctx context.Context, dir model.Obj, args model.ListArgs) ([]model.Obj, error) {
	dirPath := dir.GetPath()

	// Try to list from FS cache first
	if nodes, err := d.fs.List(dirPath); err == nil && len(nodes) > 0 {
		result := make([]model.Obj, 0, len(nodes))
		for _, node := range nodes {
			obj := &model.Object{
				ID:       node.RemoteID,
				Path:     stdpath.Join(dir.GetPath(), node.Name),
				Name:     node.Name,
				Size:     node.Size,
				Modified: time.Unix(node.ModTime, 0),
				Ctime:    time.Unix(node.CreateTime, 0),
				IsFolder: node.Type == db.TypeDir,
			}
			result = append(result, obj)
		}
		return result, nil
	}

	// Fallback to remote storage
	return d.ref.List(ctx, dir, args)
}

func (d *FsMeta) Link(ctx context.Context, file model.Obj, args model.LinkArgs) (*model.Link, error) {
	return d.ref.Link(ctx, file, args)
}

func (d *FsMeta) MakeDir(ctx context.Context, parentDir model.Obj, dirName string) error {
	obj, err := d.ref.MakeDir(ctx, parentDir, dirName)
	if err != nil {
		return err
	}
	// Also create in FS hierarchy
	if obj == nil {
		obj, err = d.ref.Get(ctx, stdpath.Join(parentDir.GetPath(), dirName))
		if err != nil {
			return err
		}
	}
	return d.fs.Mkdir(parentDir.GetPath(), dirName, obj.GetID())
}

func (d *FsMeta) Move(ctx context.Context, srcObj, dstDir model.Obj) error {
	_, err := d.ref.Move(ctx, srcObj, dstDir)
	if err != nil {
		return err
	}
	// Update metadata path in FS
	return d.fs.Move(srcObj.GetPath(), dstDir.GetPath())
}

func (d *FsMeta) Rename(ctx context.Context, srcObj model.Obj, newName string) error {
	_, err := d.ref.Rename(ctx, srcObj, newName)
	if err != nil {
		return err
	}
	// Update metadata path in FS
	return d.fs.Rename(srcObj.GetPath(), newName)
}

func (d *FsMeta) Copy(ctx context.Context, srcObj, dstDir model.Obj) error {
	_, err := d.ref.Copy(ctx, srcObj, dstDir)
	if err != nil {
		return err
	}

	// Copy metadata to new location in FS
	return d.fs.Copy(srcObj.GetPath(), dstDir.GetPath())
}

func (d *FsMeta) Remove(ctx context.Context, obj model.Obj) error {
	err := d.ref.Remove(ctx, obj)
	if err != nil {
		return err
	}
	// Remove metadata from FS
	return d.fs.Remove(obj.GetPath())

}

func (d *FsMeta) Put(ctx context.Context, dstDir model.Obj, file model.FileStreamer, up driver.UpdateProgress) error {
	obj, err := d.ref.Put(ctx, dstDir, file, up)
	if err != nil {
		return err
	}

	if obj == nil {
		// Try to get the object if not returned by Put
		obj, err = d.ref.Get(ctx, stdpath.Join(dstDir.GetPath(), file.GetName()))
		if err != nil {
			return err
		}
	}

	// Store metadata in FS
	modTime := extractMtime(ctx, file.ModTime())
	return d.fs.CreateFile(dstDir.GetPath(), file.GetName(), obj.GetID(), modTime.Unix(), obj.GetSize())
}

func (d *FsMeta) GetDetails(ctx context.Context) (*model.StorageDetails, error) {
	return d.ref.GetDetails(ctx)
}

func (d *FsMeta) SyncFs(ctx context.Context, obj model.Obj) error {
	type Item struct {
		Path string
		Obj  model.Obj
	}
	q := []Item{{Path: "/", Obj: obj}}

	for len(q) > 0 {
		p := q[0]
		q = q[1:]

		objs, err := d.ref.List(ctx, p.Obj, model.ListArgs{})
		if err != nil {
			return err
		}

		for _, o := range objs {
			if o.IsDir() {
				q = append(q, Item{Path: stdpath.Join(p.Path, o.GetName()), Obj: o})
			}
		}

		if err := d.fs.Sync(p.Path, objs); err != nil {
			return err
		}
	}

	return nil
}

func (d *FsMeta) Other(ctx context.Context, args model.OtherArgs) (interface{}, error) {
	switch args.Method {
	case "update_mod_time":
		if secs, ok := args.Data.(int64); ok {
			return nil, d.fs.UpdateModTime(args.Obj.GetPath(), secs)
		}
		return nil, errs.NotSupport
	case "sync_fs":
		root, err := d.GetRoot(ctx)
		if err != nil {
			return nil, err
		}
		return nil, d.SyncFs(ctx, root)
	case "migrate_fs":
		if path, ok := args.Data.(string); ok {
			if s, actualPath, err := op.GetStorageAndActualPath(path); err == nil {
				return nil, d.fs.MigrateFs(s.GetStorage().ID, actualPath)
			}
		}
		return nil, errs.NotSupport
	default:
		return d.ref.Other(ctx, args)
	}
}

var _ driver.Driver = (*FsMeta)(nil)
