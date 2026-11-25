// terrain-format/layout.ts — windstorm 地形数据目录与全局配置约定。
// 逆向依据：doc/TERRAIN-DATA-FORMAT.md（windstorm 仓，代码+实物双验证 2026-11-19）。

/** windstorm Settings→od 表的全局配置（Small 512×512 条目为实测基准）。 */
export interface TerrainConfig {
    /** 顶点间距（世界单位）：16 */
    cellSize: number;
    /** 高度缩放：R 通道原值 × verticalScale = 实际高度：2 */
    verticalScale: number;
    /** 瓦片阵边长（tileCount×tileCount 瓦片）：2 */
    tileCount: number;
    /** 每瓦片 cell 边数：512 */
    tileCellCount: number;
    /** 每 patch 的 cell 边数：32 */
    patchCellCount: number;
    /** patch 的 LOD 级数：6（bin 内存 lodLevels-1=5 级记录） */
    patchLodLevels: number;
    /** 数据目录配置集标识（"513-33-1" 的尾段） */
    folder: string;
}

/** 实测基准配置（Resources/Terrain/Data/513-33-1/ 对应的 od 表条目）。 */
export const SMALL_512: TerrainConfig = {
    cellSize: 16,
    verticalScale: 2,
    tileCount: 2,
    tileCellCount: 512,
    patchCellCount: 32,
    patchLodLevels: 6,
    folder: '1'
};

/** 每瓦片顶点边数 = tileCellCount + 1（513，含共享边界行列）。 */
export function vertexCountOf(cfg: TerrainConfig): number {
    return cfg.tileCellCount + 1;
}

/** 每 patch 边上的 patch 数 = tileCellCount / patchCellCount（16）。 */
export function patchCountOf(cfg: TerrainConfig): number {
    return cfg.tileCellCount / cfg.patchCellCount;
}

/** 数据根目录名：`${顶点边数}-${配置集A}-${配置集B}`（"513-33-1"）。 */
export function tileDataDirName(vertexCount: number, configA: number | string, configB: number | string): string {
    return `${vertexCount}-${configA}-${configB}`;
}

/** 瓦片子目录名：两位 tileJ+tileI（"00"/"01"/"10"/"11"）。 */
export function tileSubDirName(tileJ: number, tileI: number): string {
    return `${tileJ}${tileI}`;
}

/** 一块瓦片的 5 个数据文件路径（相对数据根目录）。 */
export interface TileFilePaths {
    heights: string;
    lightmap: string;
    textureFactors: string;
    lod: string;
    quadTree: string;
}

/** 组装一块瓦片的 5 文件路径。 */
export function tileFilePaths(dataRoot: string, cfg: TerrainConfig, tileJ: number, tileI: number): TileFilePaths {
    const dir = `${dataRoot}/${tileSubDirName(tileJ, tileI)}`;
    return {
        heights: `${dir}/Heights.png`,
        lightmap: `${dir}/Lightmap.jpg`,
        textureFactors: `${dir}/TextureFactors.jpg`,
        lod: `${dir}/LOD.bin`,
        quadTree: `${dir}/QuadTree.bin`
    };
}
