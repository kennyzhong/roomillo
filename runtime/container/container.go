package container

import (
	"context"
	"log/slog"

	"github.com/kennyzhong/roomillo-sdk/types"
)

// ContainerRoom 组合 RoomManager 与 PluginServer（设计文档第 2 章："两者对等"），
// 是 gate 看到的容器门面：Rooms 管 Room 生命周期，Plugins 管插件/Feature 注入。
type ContainerRoom struct {
	Rooms   *RoomManager
	Plugins *PluginServer
}

func NewContainerRoom(provider types.Provider, log *slog.Logger) *ContainerRoom {
	ps := NewPluginServer(provider, log)
	return &ContainerRoom{Rooms: NewManager(ps, log), Plugins: ps}
}

func (c *ContainerRoom) RegisterFeature(name string, ff types.FeatureFactory) {
	c.Plugins.RegisterFeature(name, ff)
}

func (c *ContainerRoom) GetOrCreate(cfg RoomConfig) (types.Room, error) {
	return c.Rooms.GetOrCreate(cfg)
}

func (c *ContainerRoom) Get(id string) (types.Room, bool) {
	return c.Rooms.Get(id)
}

// Api 插件 API 面容器入口（D1b）——透传给 RoomManager，语义见其注释。
func (c *ContainerRoom) Api(roomID, typeName, identity string, ctx context.Context, body []byte) (int32, []byte, error) {
	return c.Rooms.Api(roomID, typeName, identity, ctx, body)
}

func (c *ContainerRoom) Destroy(id string) error {
	return c.Rooms.Destroy(id)
}
