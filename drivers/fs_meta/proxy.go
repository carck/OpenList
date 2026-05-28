package fs_meta

import (
	"context"

	"github.com/OpenListTeam/OpenList/v4/internal/driver"
	"github.com/OpenListTeam/OpenList/v4/internal/errs"
	"github.com/OpenListTeam/OpenList/v4/internal/model"
	"github.com/OpenListTeam/OpenList/v4/internal/op"
)

type storageProxy struct {
	storage driver.Driver
}

func (p *storageProxy) GetRoot(ctx context.Context) (model.Obj, error) {
	if getRooter, ok := p.storage.(driver.GetRooter); ok {
		return getRooter.GetRoot(ctx)
	}
	switch r := p.storage.(type) {
	case driver.IRootId:
		return &model.Object{
			ID:       r.GetRootId(),
			Name:     op.RootName,
			Modified: p.storage.GetStorage().Modified,
			IsFolder: true,
			Mask:     model.Locked,
		}, nil
	case driver.IRootPath:
		return &model.Object{
			Path:     r.GetRootPath(),
			Name:     op.RootName,
			Modified: p.storage.GetStorage().Modified,
			Mask:     model.Locked,
			IsFolder: true,
		}, nil
	}
	return nil, errs.NotImplement
}

func (p *storageProxy) Get(ctx context.Context, path string) (model.Obj, error) {
	getter, ok := p.storage.(driver.Getter)
	if !ok {
		return nil, errs.NotImplement
	}
	return getter.Get(ctx, path)
}

func (p *storageProxy) List(ctx context.Context, dir model.Obj, args model.ListArgs) ([]model.Obj, error) {
	return p.storage.List(ctx, dir, args)
}

func (p *storageProxy) Link(ctx context.Context, file model.Obj, args model.LinkArgs) (*model.Link, error) {
	return p.storage.Link(ctx, file, args)
}

func (p *storageProxy) MakeDir(ctx context.Context, parentDir model.Obj, dirName string) (model.Obj, error) {
	switch s := p.storage.(type) {
	case driver.MkdirResult:
		return s.MakeDir(ctx, parentDir, dirName)
	case driver.Mkdir:
		return nil, s.MakeDir(ctx, parentDir, dirName)
	default:
		return nil, errs.NotImplement
	}
}

func (p *storageProxy) Move(ctx context.Context, srcObj, dstDir model.Obj) (model.Obj, error) {
	switch s := p.storage.(type) {
	case driver.MoveResult:
		return s.Move(ctx, srcObj, dstDir)
	case driver.Move:
		return nil, s.Move(ctx, srcObj, dstDir)
	default:
		return nil, errs.NotImplement
	}
}

func (p *storageProxy) Rename(ctx context.Context, srcObj model.Obj, newName string) (model.Obj, error) {
	switch s := p.storage.(type) {
	case driver.RenameResult:
		return s.Rename(ctx, srcObj, newName)
	case driver.Rename:
		return nil, s.Rename(ctx, srcObj, newName)
	default:
		return nil, errs.NotImplement
	}
}

func (p *storageProxy) Copy(ctx context.Context, srcObj, dstDir model.Obj) (model.Obj, error) {
	switch s := p.storage.(type) {
	case driver.CopyResult:
		return s.Copy(ctx, srcObj, dstDir)
	case driver.Copy:
		return nil, s.Copy(ctx, srcObj, dstDir)
	default:
		return nil, errs.NotImplement
	}
}

func (p *storageProxy) Remove(ctx context.Context, obj model.Obj) error {
	switch s := p.storage.(type) {
	case driver.Remove:
		return s.Remove(ctx, obj)
	default:
		return errs.NotImplement
	}
}

func (p *storageProxy) Put(ctx context.Context, dstDir model.Obj, file model.FileStreamer, up driver.UpdateProgress) (model.Obj, error) {
	switch s := p.storage.(type) {
	case driver.PutResult:
		return s.Put(ctx, dstDir, file, up)
	case driver.Put:
		return nil, s.Put(ctx, dstDir, file, up)
	default:
		return nil, errs.NotImplement
	}
}

func (p *storageProxy) GetDetails(ctx context.Context) (*model.StorageDetails, error) {
	withDetails, ok := p.storage.(driver.WithDetails)
	if !ok {
		return nil, errs.NotImplement
	}
	return withDetails.GetDetails(ctx)
}

func (p *storageProxy) Other(ctx context.Context, args model.OtherArgs) (interface{}, error) {
	other, ok := p.storage.(driver.Other)
	if !ok {
		return nil, errs.NotImplement
	}
	return other.Other(ctx, args)
}
