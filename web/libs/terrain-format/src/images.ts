// terrain-format/images.ts — Heights/TextureFactors 的 RGBA↔通道层转换。
// PNG/JPEG 编码解码在调用方（canvas.toBlob / 服务端图像库），本模块只做 RGBA 像素数组与
// 语义通道层之间的转换。windstorm 消费口径（re() 顶点构建）：
//   heights = RGBA 展平数组的 R 通道（4×stride），G/B/A 未消费；
//   textureFactors = R/G 两通道权重（/255），B/A 未消费。

/** 从 Heights.png 的 RGBA 展平像素抽取高度 R 通道层。 */
export function heightsFromRGBA(rgba: Uint8Array): Uint8Array {
    const n = rgba.length / 4;
    const out = new Uint8Array(n);
    for (let i = 0; i < n; i++) out[i] = rgba[i * 4];
    return out;
}

/** 高度 R 通道层 → RGBA 展平像素（R = 高度，G/B/A 填 255——windstorm 不消费）。 */
export function heightsToRGBA(heightR: Uint8Array): Uint8Array {
    const out = new Uint8Array(heightR.length * 4);
    for (let i = 0; i < heightR.length; i++) {
        out[i * 4] = heightR[i];
        out[i * 4 + 1] = 255;
        out[i * 4 + 2] = 255;
        out[i * 4 + 3] = 255;
    }
    return out;
}

export interface TextureWeights {
    /** R 通道权重层（0..255，shader 里 /255） */
    w0: Uint8Array;
    /** G 通道权重层 */
    w1: Uint8Array;
}

/** 从 TextureFactors.jpg 的 RGBA 展平像素抽取 R/G 双权重层。 */
export function weightsFromRGBA(rgba: Uint8Array): TextureWeights {
    const n = rgba.length / 4;
    const w0 = new Uint8Array(n);
    const w1 = new Uint8Array(n);
    for (let i = 0; i < n; i++) {
        w0[i] = rgba[i * 4];
        w1[i] = rgba[i * 4 + 1];
    }
    return { w0, w1 };
}

/** R/G 双权重层 → RGBA 展平像素（R = w0，G = w1，B/A 填 255——windstorm 不消费）。 */
export function weightsToRGBA(w0: Uint8Array, w1: Uint8Array): Uint8Array {
    if (w0.length !== w1.length) throw new Error(`weights length mismatch: ${w0.length} != ${w1.length}`);
    const out = new Uint8Array(w0.length * 4);
    for (let i = 0; i < w0.length; i++) {
        out[i * 4] = w0[i];
        out[i * 4 + 1] = w1[i];
        out[i * 4 + 2] = 255;
        out[i * 4 + 3] = 255;
    }
    return out;
}
