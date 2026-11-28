// Package blob 是内容寻址的不可变文件存储插件——等价于 cloudillo-rs 的
// cloudillo-file + blob-adapter 思路：按内容哈希存取，同内容只存一份。
// 图片变体生成、元数据索引等超出 PoC 范围，见 README 映射表。
package blob

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/kennyzhong/roomillo-sdk/types"
)

// BlobStore 持久化接口（接口归使用方）。实现必须并发安全。
type BlobStore interface {
	Put(data []byte) (hash string, err error)
	Get(hash string) ([]byte, error)
}

type Plugin struct {
	store BlobStore
}

func New(store BlobStore) *Plugin { return &Plugin{store: store} }

func (p *Plugin) Name() string { return "blob" }

func (p *Plugin) Init(_ types.RoomContext) error { return nil }

func (p *Plugin) Close() error { return nil }

// HashOf 计算内容哈希——数据规则：blob 的"地址"就是内容本身。
func HashOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Put 写入内容，返回其哈希地址。
func (p *Plugin) Put(data []byte) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("empty blob")
	}
	return p.store.Put(data)
}

// Get 按哈希读取内容。
func (p *Plugin) Get(hash string) ([]byte, error) {
	if len(hash) != 64 { // sha256 hex 长度
		return nil, fmt.Errorf("invalid hash")
	}
	return p.store.Get(hash)
}
