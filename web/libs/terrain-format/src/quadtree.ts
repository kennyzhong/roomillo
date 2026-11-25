// terrain-format/quadtree.ts — QuadTree.bin（拾取四叉树）的读写 + 完全树生成。
// 布局：9B × 节点数，先序遍历（父 → 子0 子树 → 子1 子树 → 子2 → 子3）。
// 每节点：u16 LE gx + u16 LE gy + u16 LE span + u8 leaf + u8 minHeightRaw + u8 maxHeightRaw。
// span 单位 = 顶点格数（根 = vertexCount 513 → 逐级 2 分 +1 → 257/129/65/33/17/9）。
// 原始高度 × verticalScale = 实际高度。实测 00/QuadTree.bin = 49149B = 9 × 5461（完全 6 级）。

export interface QuadNode {
    /** 先序扁平数组内的自索引（根 = 0） */
    index: number;
    parentIndex: number;
    /** 层深（根 = 0） */
    depth: number;
    /** 覆盖区左上 X（顶点格坐标） */
    gx: number;
    /** 覆盖区左上 Y */
    gy: number;
    /** 覆盖边长（顶点格数） */
    span: number;
    leaf: boolean;
    /** 区内最小高度原值（× verticalScale = 实际） */
    minHRaw: number;
    /** 区内最大高度原值 */
    maxHRaw: number;
    /** ×verticalScale 后的实际高度（构造时若传 verticalScale 则填充） */
    worldMinH: number | null;
    worldMaxH: number | null;
    /** 四子索引（叶子为空数组）；顺序 = 左上/右上/左下/右下 */
    children: number[];
}

/** 读 QuadTree.bin → 先序扁平节点数组（根 = index 0）。 */
export function readQuadTreeBin(buf: Uint8Array, verticalScale?: number): QuadNode[] {
    const nodes: QuadNode[] = [];
    let pos = 0;
    const rd16 = (): number => {
        const v = buf[pos] | (buf[pos + 1] << 8);
        pos += 2;
        return v;
    };
    const parse = (parentIndex: number, depth: number): number => {
        const gx = rd16();
        const gy = rd16();
        const span = rd16();
        const leaf = buf[pos] === 1;
        const minHRaw = buf[pos + 1];
        const maxHRaw = buf[pos + 2];
        pos += 3;
        const index = nodes.length;
        nodes.push({
            index,
            parentIndex,
            depth,
            gx,
            gy,
            span,
            leaf,
            minHRaw,
            maxHRaw,
            worldMinH: verticalScale === undefined ? null : minHRaw * verticalScale,
            worldMaxH: verticalScale === undefined ? null : maxHRaw * verticalScale,
            children: []
        });
        if (parentIndex >= 0) nodes[parentIndex].children.push(index);
        if (!leaf) {
            for (let i = 0; i < 4; i++) parse(index, depth + 1);
        }
        return index;
    };
    parse(-1, 0);
    if (pos !== buf.length) {
        throw new Error(`QuadTree.bin trailing bytes: consumed ${pos} of ${buf.length}`);
    }
    return nodes;
}

/** 写 QuadTree.bin：从根节点先序深度优先序列化（节点顺序与 windstorm af.parse 对齐）。 */
export function writeQuadTreeBin(nodes: QuadNode[], rootIndex = 0, verticalScale?: number): Uint8Array {
    const out: number[] = [];
    const emit = (idx: number): void => {
        const n = nodes[idx];
        out.push(n.gx & 0xFF, (n.gx >> 8) & 0xFF, n.gy & 0xFF, (n.gy >> 8) & 0xFF,
            n.span & 0xFF, (n.span >> 8) & 0xFF, n.leaf ? 1 : 0, n.minHRaw & 0xFF, n.maxHRaw & 0xFF);
        for (const c of n.children) emit(c);
    };
    emit(rootIndex);
    return new Uint8Array(out);
}

/**
 * 从高度 R 通道数组生成完全 depth+1 级四叉树（导出用：结构固定无分支决策）。
 * span 逐级 = ((span-1) >> 1) + 1（513 → 257 → … → 9）；子区左上 = 父左上 + i × 半步（重叠 1 顶点）。
 * minHRaw/maxHRaw = 区内顶点（含重叠边界）的高度 min/max。
 * @param heightR 高度 R 通道抽取数组（heightsFromRGBA 输出），长度 = vertexCount²
 */
export function buildFullQuadTree(heightR: Uint8Array, vertexCount: number, depth: number, verticalScale?: number): QuadNode[] {
    const nodes: QuadNode[] = [];
    const spanAt = (level: number): number => ((vertexCount - 1) >> level) + 1;
    const build = (parentIndex: number, depthNow: number, gx: number, gy: number): number => {
        const span = spanAt(depthNow);
        const leaf = depthNow === depth;
        let minHRaw = 255;
        let maxHRaw = 0;
        if (leaf) {
            // 叶区顶点（含重叠边界行/列）取 min/max
            for (let y = gy; y < gy + span; y++) {
                for (let x = gx; x < gx + span; x++) {
                    const v = heightR[y * vertexCount + x];
                    if (v < minHRaw) minHRaw = v;
                    if (v > maxHRaw) maxHRaw = v;
                }
            }
        } else {
            minHRaw = 0;
            maxHRaw = 255;
        }
        const index = nodes.length;
        nodes.push({
            index,
            parentIndex,
            depth: depthNow,
            gx,
            gy,
            span,
            leaf,
            minHRaw,
            maxHRaw,
            worldMinH: verticalScale === undefined ? null : minHRaw * verticalScale,
            worldMaxH: verticalScale === undefined ? null : maxHRaw * verticalScale,
            children: []
        });
        if (parentIndex >= 0) nodes[parentIndex].children.push(index);
        if (!leaf) {
            const half = (span - 1) >> 1;
            for (let cy = 0; cy < 2; cy++) {
                for (let cx = 0; cx < 2; cx++) {
                    build(index, depthNow + 1, gx + cx * half, gy + cy * half);
                }
            }
        }
        return index;
    };
    build(-1, 0, 0, 0);
    return nodes;
}
