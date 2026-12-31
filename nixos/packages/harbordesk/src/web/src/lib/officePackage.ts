import JSZip from 'jszip';

// Bound expansion before handing a package to a renderer that creates its own ZIP reader.
export async function inspectOfficePackage(buffer: ArrayBuffer, signal?: AbortSignal) {
  const zip = await JSZip.loadAsync(buffer);
  const entries = Object.values(zip.files).filter((file) => !file.dir);
  if (entries.length > 8192) throw new Error('文档包含过多文件，请下载后打开');
  let remaining = 128 * 1024 * 1024;
  for (const entry of entries) {
    signal?.throwIfAborted();
    const limit = Math.min(remaining, (/\.(xml|rels)$/i.test(entry.name) ? 16 : 48) * 1024 * 1024);
    const declared = (entry as unknown as { _data?: { uncompressedSize: number } })._data
      ?.uncompressedSize;
    if (declared != null && declared > limit) throw new Error('文档解压体积超出预览上限');
    await new Promise<void>((resolve, reject) => {
      const stream = (
        entry as unknown as {
          internalStream(type: 'uint8array'): JSZip.JSZipStreamHelper<Uint8Array>;
        }
      ).internalStream('uint8array');
      let size = 0;
      stream
        .on('data', (data) => {
          size += data.byteLength;
          if (signal?.aborted || size > limit) {
            stream.pause();
            reject(signal?.reason ?? new Error('文档解压体积超出预览上限'));
          }
        })
        .on('error', reject)
        .on('end', () => {
          remaining -= size;
          resolve();
        })
        .resume();
    });
  }
  return zip;
}
