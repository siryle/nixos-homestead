import { parse } from 'pptxtojson';
import { inspectOfficePackage } from './officePackage';

self.onmessage = async ({ data }: MessageEvent<ArrayBuffer>) => {
  try {
    const zip = await inspectOfficePackage(data);
    const deck = await parse(data, { imageMode: 'base64', videoMode: 'none', audioMode: 'none' });
    if (deck.slides.length > 500) throw new Error('演示文稿超过 500 页，请下载后查看');
    // Extract only embedded raster posters. Never load links or run slide media.
    const posters: Record<string, string> = Object.create(null);
    const rasterCache = new Map<string, string>();
    for (const [name, file] of Object.entries(zip.files)) {
      if (!/^ppt\/slides\/slide\d+\.xml$/.test(name)) continue;
      const xml = await file.async('string');
      if (!/<a:(audio|video)File\b/.test(xml)) continue;
      const rels = await zip
        .file(name.replace('slides/', 'slides/_rels/') + '.rels')
        ?.async('string');
      if (!rels) continue;
      const targets = new Map<string, string>();
      for (const [rel] of rels.matchAll(/<Relationship\s[^>]*>/g)) {
        const id = /\bId=["']([^"']+)["']/.exec(rel)?.[1];
        const rawTarget = /\bTarget=["']([^"']+)["']/.exec(rel)?.[1];
        if (!id || !rawTarget) continue;
        const normalized = rawTarget.replace(/^\/+/, '').replace(/^\.\.\//, 'ppt/');
        if (/^ppt\/media\/[^/]+$/i.test(normalized)) {
          targets.set(id, normalized);
        }
      }
      for (const [pic] of xml.matchAll(/<p:pic\b[^>]*>[\s\S]*?<\/p:pic>/g)) {
        const media = targets.get(
          /<a:(?:audio|video)File\b[^>]*r:link=["']([^"']+)["']/.exec(pic)?.[1] ?? '',
        );
        const raster = targets.get(/<a:blip\b[^>]*r:embed=["']([^"']+)["']/.exec(pic)?.[1] ?? '');
        if (!media || !raster || !/\.(png|jpe?g)$/i.test(raster)) continue;
        if (posters[media]) continue;
        let dataUrl = rasterCache.get(raster);
        if (!dataUrl) {
          const content = await zip.file(raster)?.async('base64');
          if (!content) continue;
          dataUrl =
            'data:image/' + (/\.png$/i.test(raster) ? 'png' : 'jpeg') + ';base64,' + content;
          rasterCache.set(raster, dataUrl);
        }
        posters[media] = dataUrl;
      }
    }
    self.postMessage({ deck, posters });
  } catch (error) {
    self.postMessage({ error: error instanceof Error ? error.message : '无法解析演示文稿' });
  }
};
