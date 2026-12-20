export async function isAnimatedPNG(file: File) {
  let offset = 8;
  while (offset + 12 <= file.size) {
    const header = new Uint8Array(await file.slice(offset, offset + 8).arrayBuffer());
    if (header.length < 8) return false;
    const length = new DataView(header.buffer).getUint32(0);
    const type = String.fromCharCode(...header.subarray(4, 8));
    if (type === 'acTL') return true;
    if (type === 'IDAT' || type === 'IEND') return false;
    offset += 12 + length;
  }
  return false;
}

// CSS backgrounds respect finite WebP loop counts. Change only ANIM's play
// count for persistent scenery, without decoding frames or copying their data.
export async function loopingWebP(file: File): Promise<File | undefined> {
  const header = new Uint8Array(await file.slice(0, 30).arrayBuffer());
  if (header.length < 30 || String.fromCharCode(...header.subarray(0, 4)) !== 'RIFF' ||
      String.fromCharCode(...header.subarray(8, 16)) !== 'WEBPVP8X' || !(header[20] & 2)) return;
  let offset = 20 + new DataView(header.buffer).getUint32(16, true);
  offset += offset % 2;
  while (offset + 14 <= file.size) {
    const chunk = new DataView(await file.slice(offset, offset + 14).arrayBuffer());
    const length = chunk.getUint32(4, true);
    if (offset + 8 + length > file.size) break;
    const type = String.fromCharCode(...new Uint8Array(chunk.buffer, 0, 4));
    if (type === 'ANIM') {
      if (length !== 6 || !chunk.getUint16(12, true)) break;
      return new File([file.slice(0, offset + 12), new Uint8Array(2), file.slice(offset + 14)],
        file.name, { type: 'image/webp', lastModified: file.lastModified });
    }
    if (type === 'ANMF') break;
    offset += 8 + length + length % 2;
  }
  return file;
}
