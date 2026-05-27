package fs_meta

import (
	"context"
	"net/http"
	stdpath "path"
	"strconv"
	"time"

	"github.com/OpenListTeam/OpenList/v4/internal/conf"
	"github.com/OpenListTeam/OpenList/v4/internal/db"
	"github.com/OpenListTeam/OpenList/v4/internal/driver"
	"github.com/OpenListTeam/OpenList/v4/internal/errs"
	"github.com/OpenListTeam/OpenList/v4/internal/fs"
	"github.com/OpenListTeam/OpenList/v4/internal/model"
	"github.com/OpenListTeam/OpenList/v4/internal/op"
	"github.com/OpenListTeam/OpenList/v4/pkg/utils"
)

type FsMeta struct {
	model.Storage
	Addition
	fs *db.DBFS
}

func (d *FsMeta) Config() driver.Config {
	return config
}

func (d *FsMeta) GetAddition() driver.Additional {
	return &d.Addition
}

func (d *FsMeta) Init(ctx context.Context) error {
	d.RemotePath = utils.FixAndCleanPath(d.RemotePath)

	fs, err := db.OpenFS(d.Storage.ID)
	d.fs = fs
	return err
}

func (d *FsMeta) Drop(ctx context.Context) error {
	return nil
}

func (Addition) GetRootPath() string {
	return "/"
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
	remoteStorage, remoteActualPath, err := op.GetStorageAndActualPath(d.RemotePath)
	if err != nil {
		return nil, err
	}
	remoteActualPath = stdpath.Join(remoteActualPath, path)

	remoteObj, err := op.Get(ctx, remoteStorage, remoteActualPath)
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
	remoteStorage, remoteActualPath, err := op.GetStorageAndActualPath(d.RemotePath)
	if err != nil {
		return nil, err
	}

	remoteActualDir := stdpath.Join(remoteActualPath, dir.GetPath())
	return op.List(ctx, remoteStorage, remoteActualDir, args)
}

func (d *FsMeta) Link(ctx context.Context, file model.Obj, args model.LinkArgs) (*model.Link, error) {
	remoteStorage, remoteActualPath, err := op.GetStorageAndActualPath(d.RemotePath)
	if err != nil {
		return nil, err
	}
	remoteActualPath = stdpath.Join(remoteActualPath, file.GetPath())
	link, _, err := op.Link(ctx, remoteStorage, remoteActualPath, args)
	return link, err
}

func (d *FsMeta) MakeDir(ctx context.Context, parentDir model.Obj, dirName string) error {
	path := stdpath.Join(d.RemotePath, parentDir.GetPath(), dirName)
	err := fs.MakeDir(ctx, path)
	if err != nil {
		return err
	}

	obj, err := fs.Get(ctx, path, &fs.GetArgs{})
	if err != nil {
		return err
	}

	// Also create in FS hierarchy
	return d.fs.Mkdir(parentDir.GetPath(), dirName, obj.GetID())
}

func (d *FsMeta) Move(ctx context.Context, srcObj, dstDir model.Obj) error {
	src := stdpath.Join(d.RemotePath, srcObj.GetPath())
	dst := stdpath.Join(d.RemotePath, dstDir.GetPath())
	_, err := fs.Move(ctx, src, dst)
	if err != nil {
		return err
	}
	// Update metadata path in FS
	return d.fs.Move(srcObj.GetPath(), dstDir.GetPath())
}

func (d *FsMeta) Rename(ctx context.Context, srcObj model.Obj, newName string) error {
	oldPath := srcObj.GetPath()

	err := fs.Rename(ctx, stdpath.Join(d.RemotePath, oldPath), newName)
	if err != nil {
		return err
	}
	// Update metadata path in FS
	return d.fs.Rename(oldPath, newName)
}

func (d *FsMeta) Copy(ctx context.Context, srcObj, dstDir model.Obj) error {
	dst := stdpath.Join(d.RemotePath, dstDir.GetPath())
	src := stdpath.Join(d.RemotePath, srcObj.GetPath())
	_, err := fs.Copy(ctx, src, dst)
	if err != nil {
		return err
	}

	// Copy metadata to new location in FS
	return d.fs.Copy(srcObj.GetPath(), dstDir.GetPath())
}

func (d *FsMeta) Remove(ctx context.Context, obj model.Obj) error {
	err := fs.Remove(ctx, stdpath.Join(d.RemotePath, obj.GetPath()))
	if err != nil {
		return err
	}
	// Remove metadata from FS
	return d.fs.Remove(obj.GetPath())

}

func (d *FsMeta) Put(ctx context.Context, dstDir model.Obj, file model.FileStreamer, up driver.UpdateProgress) error {
	remoteStorage, remoteActualPath, err := op.GetStorageAndActualPath(d.RemotePath)
	if err != nil {
		return err
	}

	dstPath := stdpath.Join(remoteActualPath, dstDir.GetPath())

	// Put the file
	err = op.Put(ctx, remoteStorage, dstPath, file, up)
	if err != nil {
		return err
	}

	remoteFile, err := op.Get(ctx, remoteStorage, stdpath.Join(dstPath, file.GetName()))
	if err != nil {
		return err
	}

	// Store metadata in FS
	modTime := extractMtime(ctx, file.ModTime())
	return d.fs.CreateFile(dstDir.GetPath(), file.GetName(), remoteFile.GetID(), modTime.Unix(), remoteFile.GetSize())
}

func (d *FsMeta) GetDetails(ctx context.Context) (*model.StorageDetails, error) {
	remoteStorage, err := fs.GetStorage(d.RemotePath, &fs.GetStoragesArgs{})
	if err != nil {
		return nil, errs.NotImplement
	}
	remoteDetails, err := op.GetStorageDetails(ctx, remoteStorage)
	if err != nil {
		return nil, err
	}
	return &model.StorageDetails{
		DiskUsage: remoteDetails.DiskUsage,
	}, nil
}

func (d *FsMeta) SyncFs(ctx context.Context, path string) error {
	q := []string{path}

	for len(q) > 0 {
		p := q[0]
		q = q[1:]

		objs, err := fs.List(ctx, stdpath.Join(d.RemotePath, p), &fs.ListArgs{})
		if err != nil {
			return err
		}

		d.fs.Sync(p, objs)

		for _, o := range objs {
			if o.IsDir() {
				q = append(q, stdpath.Join(p, o.GetName()))
			}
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
		return nil, d.SyncFs(ctx, d.GetRootPath())
	default:
		return fs.Other(ctx, model.FsOtherArgs{
			Path:   stdpath.Join(d.RemotePath, args.Obj.GetPath()),
			Method: args.Method,
			Data:   args.Data,
		})
	}
}

var _ driver.Driver = (*FsMeta)(nil)
