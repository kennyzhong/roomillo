// terrain-format/lod.ts — LOD.bin（patch LOD 误差表）的读写。
// 布局：24B × patchCount² × (patchLodLevels-1)，patch 外层（row-major）× 非最高 LOD 级内层。
// 每记录：u32 LE maxErrorU + u32 LE maxErrorV + f64 LE maxErrorHeight1 + f64 LE maxErrorHeight2。
// maxErrorU/V 为 tile 内绝对坐标（消费侧读出后 + originU/V）；MVP 导出可全 0（LOD 恒最高级）。

export interface LodRecord {
    patchRow: number;
    patchCol: number;
    /** LOD 级（1..patchLodLevels-1；level 0 不落盘，恒零初始化） */
    level: number;
    maxErrorU: number;
    maxErrorV: number;
    height1: number;
    height2: number;
}

/** 记录总数（长度校验用）= patchCount² × (lodLevels-1)。 */
export function lodRecordCount(patchCount: number, lodLevels: number): number {
    return patchCount * patchCount * (lodLevels - 1);
}

/** 某 patch 某 LOD 级记录在 bin 内的字节偏移（与 windstorm ka.getLodInfoFromObject2 对齐）。 */
export function lodRecordOffset(patchRow: number, patchCol: number, level: number, patchCount: number, lodLevels: number): number {
    return 24 * ((patchRow * patchCount + patchCol) * (lodLevels - 1) + (level - 1));
}

/** 读 LOD.bin → 记录数组（含 patch/level 定位；值原样读出，不做 origin 偏移）。 */
export function readLODBin(buf: Uint8Array, patchCount: number, lodLevels: number): LodRecord[] {
    const count = lodRecordCount(patchCount, lodLevels);
    if (buf.length !== count * 24) {
        throw new Error(`LOD.bin size mismatch: ${buf.length} != ${count * 24}`);
    }
    const view = new DataView(buf.buffer, buf.byteOffset, buf.byteLength);
    const records: LodRecord[] = [];
    for (let patchRow = 0; patchRow < patchCount; patchRow++) {
        for (let patchCol = 0; patchCol < patchCount; patchCol++) {
            for (let level = 1; level <= lodLevels - 1; level++) {
                const o = lodRecordOffset(patchRow, patchCol, level, patchCount, lodLevels);
                records.push({
                    patchRow,
                    patchCol,
                    level,
                    maxErrorU: view.getUint32(o, true),
                    maxErrorV: view.getUint32(o + 4, true),
                    height1: view.getFloat64(o + 8, true),
                    height2: view.getFloat64(o + 16, true)
                });
            }
        }
    }
    return records;
}

/** 写 LOD.bin：按 patchCount/lodLevels 重排记录（定位字段决定落位，长度必须齐）。 */
export function writeLODBin(records: LodRecord[], patchCount: number, lodLevels: number): Uint8Array {
    const count = lodRecordCount(patchCount, lodLevels);
    const out = new Uint8Array(count * 24);
    const view = new DataView(out.buffer);
    const map = new Map<string, LodRecord>();
    for (const r of records) map.set(`${r.patchRow},${r.patchCol},${r.level}`, r);
    for (let patchRow = 0; patchRow < patchCount; patchRow++) {
        for (let patchCol = 0; patchCol < patchCount; patchCol++) {
            for (let level = 1; level <= lodLevels - 1; level++) {
                const r = map.get(`${patchRow},${patchCol},${level}`);
                if (!r) throw new Error(`LOD record missing: patch(${patchRow},${patchCol}) level ${level}`);
                const o = lodRecordOffset(patchRow, patchCol, level, patchCount, lodLevels);
                view.setUint32(o, r.maxErrorU >>> 0, true);
                view.setUint32(o + 4, r.maxErrorV >>> 0, true);
                view.setFloat64(o + 8, r.height1, true);
                view.setFloat64(o + 16, r.height2, true);
            }
        }
    }
    return out;
}

/** MVP 捷径：全 0 误差表（LOD 恒最高级，渲染正确、无降级优化）。 */
export function emptyLODRecords(patchCount: number, lodLevels: number): LodRecord[] {
    const records: LodRecord[] = [];
    for (let patchRow = 0; patchRow < patchCount; patchRow++)
        for (let patchCol = 0; patchCol < patchCount; patchCol++)
            for (let level = 1; level <= lodLevels - 1; level++)
                records.push({ patchRow, patchCol, level, maxErrorU: 0, maxErrorV: 0, height1: 0, height2: 0 });
    return records;
}
