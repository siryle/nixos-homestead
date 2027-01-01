import { lazy, Suspense, useEffect, useMemo, useState } from 'react';
import { ExternalLink, FileText, Folder } from 'lucide-react';
import { request } from '../api';
import { renderMarkdownSafe } from '../lib/markdown';

const DocxPreview = lazy(() =>
  import('./DocxPreview').then((m) => ({ default: m.DocxPreview })),
);
const XlsxPreview = lazy(() =>
  import('./XlsxPreview').then((m) => ({ default: m.XlsxPreview })),
);
const PptxPreview = lazy(() =>
  import('./PptxPreview').then((m) => ({ default: m.PptxPreview })),
);
const DxfPreview = lazy(() =>
  import('./DxfPreview').then((m) => ({ default: m.DxfPreview })),
);
const AudioPlayer = lazy(() =>
  import('./AudioPlayer').then((m) => ({ default: m.AudioPlayer })),
);
const VideoPlayer = lazy(() =>
  import('./VideoPlayer').then((m) => ({ default: m.VideoPlayer })),
);

type ShareInfo = {
  share: { note?:string;zip?:boolean;collect?: boolean; maxDownloads?: number; name: string; isDir: boolean; allowDownload: boolean };
  unlocked: boolean;
  kind: string;
  ext?: string;
};
type SharedFile = {
  name: string;
  relPath: string;
  isDir: boolean;
  kind: string;
  ext?: string;
};
export function PublicShareView({ token }: { token: string }) {
  const base = '/api/public/shares/' + encodeURIComponent(token);
  const [info, setInfo] = useState<ShareInfo | null>(null);
  const [code, setCode] = useState('');
  const [error, setError] = useState('');
  const [sub, setSub] = useState('');
  const [batch,pick]=useState<string[]>([])
  useEffect(()=>pick([]),[base,sub])
  const [items, setItems] = useState<SharedFile[]>([]);
  const [preview, setPreview] = useState<SharedFile | null>(null);
  const [text, setText] = useState('');
  const [revision, setRevision] = useState(0);
  const [loading, setLoading] = useState(false);
  const [unlocking, setUnlocking] = useState(false);
  useEffect(() => {
    const controller = new AbortController();
    setError('');
    setLoading(true);
    void request<ShareInfo>(base + '/', { signal: controller.signal })
      .then((data) => {
        if (controller.signal.aborted) return;
        setInfo(data);
        if (data.unlocked && !data.share.isDir && !data.share.maxDownloads)
          setPreview({
            name: data.share.name,
            relPath: '',
            isDir: false,
            kind: data.kind,
            ext: data.ext,
          });
      })
      .catch((e) => {
        if (!controller.signal.aborted) setError(e.message);
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [base, revision]);
  useEffect(() => {
    if (!info?.unlocked || info.share.collect || !info.share.isDir) return;
    const controller = new AbortController();
    setLoading(true);
    void request<{ items: SharedFile[] }>(
      base + '/list?' + new URLSearchParams({ sub }),
      { signal: controller.signal },
    )
      .then((d) => {
        if (!controller.signal.aborted) setItems(d.items);
      })
      .catch((e) => {
        if (!controller.signal.aborted) setError(e.message);
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [base, info, sub]);
  const raw = (file: SharedFile, download = false) =>
    base +
    '/raw?' +
    new URLSearchParams({
      sub: file.relPath,
      ...(download ? { download: '1' } : {}),
    });
  const previewExt = (
    preview?.ext ||
    (preview?.name.includes('.') ? preview.name.split('.').pop() : '') ||
    ''
  ).toLowerCase();
  const isSharedDocx = Boolean(preview && (preview.kind === 'docx' || previewExt === 'docx'));
  const isSharedXlsx = Boolean(preview && (preview.kind === 'xlsx' || previewExt === 'xlsx'));
  const isSharedPptx = Boolean(preview && (preview.kind === 'pptx' || previewExt === 'pptx'));
  const isSharedDxf = Boolean(preview && (preview.kind === 'dxf' || preview.kind === 'cad' || previewExt === 'dxf'));
  const isSharedMarkdown = Boolean(
    preview && (previewExt === 'md' || previewExt === 'markdown' || previewExt === 'mdx'),
  );
  const renderedMarkdown = useMemo(
    () => (isSharedMarkdown ? renderMarkdownSafe(text) : ''),
    [isSharedMarkdown, text],
  );
  useEffect(() => {
    if (
      !preview ||
      isSharedDocx ||
      isSharedXlsx ||
      isSharedPptx ||
      isSharedDxf ||
      (preview.kind !== 'code' &&
        !isSharedMarkdown &&
        !/^(txt|json|ya?ml|conf|log)$/i.test(previewExt))
    )
      return;
    const controller = new AbortController();
    setText('正在读取…');
    void fetch(raw(preview), { signal: controller.signal })
      .then(async (response) => {
        if (!response.ok) throw new Error('文件预览读取失败');
        const limit = 4 * 1024 * 1024;
        if (Number(response.headers.get('Content-Length')) > limit)
          throw new Error('文件超过 4 MB，请下载后查看');
        if (!response.body) throw new Error('浏览器不支持流式读取');
        const reader = response.body.getReader();
        const chunks: Uint8Array[] = [];
        let size = 0;
        for (;;) {
          const { done, value } = await reader.read();
          if (done) break;
          size += value.length;
          if (size > limit) {
            await reader.cancel();
            throw new Error('文件超过 4 MB，请下载后查看');
          }
          chunks.push(value);
        }
        return new Blob(chunks as BlobPart[]).text();
      })
      .then((value) => {
        if (!controller.signal.aborted) setText(value);
      })
      .catch((e) => {
        if (!controller.signal.aborted) {
          const msg = e instanceof Error ? e.message : '文件预览读取失败';
          setError(msg);
          setText(`无法加载文件预览：${msg}`);
        }
      });
    return () => controller.abort();
  }, [preview, base]);

  const sharedSiblings = useMemo(
    () =>
      items
        .filter((it) => !it.isDir)
        .map((it) => {
          const k =
            it.kind === 'video'
              ? 'vid'
              : it.kind === 'audio'
                ? 'audio'
                : it.kind === 'image'
                  ? 'img'
                  : 'text';
          return {
            id: it.relPath || it.name,
            mount: 'share',
            name: it.name,
            kind: k as 'vid' | 'audio' | 'img' | 'text',
            cat: k as 'vid' | 'audio' | 'img' | 'code',
            size: '',
            mtime: '',
            perm: '',
            folder: '',
            rawUrl: raw(it),
          };
        }),
    [items, base],
  );
  return (
    <main className="min-h-screen bg-[var(--bg)] text-[var(--fg)] p-6">
      <div className="max-w-4xl mx-auto space-y-5">
        <header className="border-b border-[var(--border)] pb-4">
          <div className="text-xs text-[var(--fg-2)]">
            HarborDesk · 文件分享
          </div>
          <h1 className="text-xl font-semibold">
            {info?.share.name || '外链分享'}
          </h1>
        </header>
        {loading && <p role="status">正在加载…</p>}
        {error && (
          <p role="alert" className="text-sm text-[var(--danger)]">
            {error}
          </p>
        )}
        {info && !info.unlocked && (
          <form
            className="flex gap-3"
            onSubmit={(e) => {
              e.preventDefault();
              if (unlocking) return;
              setUnlocking(true);
              setError('');
              void request(base + '/unlock', {
                method: 'POST',
                body: JSON.stringify({ password: code }),
              })
                .then(() => setRevision((n) => n + 1))
                .catch((e) => setError(e.message))
                .finally(() => setUnlocking(false));
            }}
          >
            <input
              type="password"
              aria-label="提取码"
              placeholder="输入提取码"
              disabled={unlocking}
              value={code}
              onChange={(e) => setCode(e.target.value)}
              className="border border-[var(--border)] rounded-lg px-3 py-2 bg-[var(--surface)] disabled:opacity-60"
            />
            <button
              type="submit"
              disabled={unlocking}
              className="px-4 rounded-lg bg-[var(--accent-btn)] hover:bg-[var(--accent-btn-hover)] text-white disabled:opacity-60 cursor-pointer"
            >
              {unlocking ? '验证中…' : '打开分享'}
            </button>
          </form>
        )}
        {info?.unlocked&&info.share.note&&<p className="whitespace-pre-wrap break-words">{info.share.note}</p>}
        {info?.unlocked&&info.share.collect&&<label className="grid gap-4 rounded-xl border border-[var(--border)] p-5">上传文件 · 单个最多 512 MiB，链接累计 5 GiB
          <input type="file" disabled={loading} onChange={async e=>{
            const file=e.target.files?.[0]; if(!file)return;
            e.target.value='';setLoading(true);setError('');setText('');
            try{await request(base+'/collect?'+new URLSearchParams({name:file.name}),{method:'POST',body:file,headers:{'X-HarborDesk-Upload':'1','Content-Type':'application/octet-stream'}});setText('上传完成')}
            catch(e){setError((e as Error).message)}finally{setLoading(false)}
          }}/>{text}</label>}
        {info?.unlocked&&!info.share.collect&&!!info.share.maxDownloads&&!info.share.isDir&&<a href={base+'/raw?download=1'}>下载文件</a>}
        {info?.unlocked && !info.share.collect && (
          <>
            {info.share.isDir && (
              <>
                <nav className="flex flex-wrap gap-3 text-sm">
                  <button
                    type="button"
                    className="cursor-pointer hover:text-[var(--accent)] transition-colors"
                    onClick={() => {
                      setSub('');
                      setPreview(null);
                    }}
                  >
                    根目录
                  </button>
                  {sub
                    .split('/')
                    .filter(Boolean)
                    .map((part, i, parts) => {
                      const prefix = parts.slice(0, i + 1).join('/');
                      return (
                        <button
                          key={prefix}
                          type="button"
                          className="cursor-pointer hover:text-[var(--accent)] transition-colors"
                          onClick={() => {
                            setSub(prefix);
                            setPreview(null);
                          }}
                        >
                          / {part}
                        </button>
                      );
                    })}
                </nav>
                <div className="border border-[var(--border)] rounded-xl bg-[var(--surface)]">
                  {batch.length>0&&<div className="p-3"><a className="text-[var(--accent)]" href={base+'/zip?'+new URLSearchParams(batch.map(n=>['file',n]))}>打包下载 · {batch.length} 项</a></div>}
                  {items.map((file) => (
                    <div
                      key={file.relPath}
                      className="p-3 flex items-center gap-2 border-b last:border-b-0 border-[var(--border)] text-sm"
                    >
                      {info.share.zip&&info.share.allowDownload&&!file.isDir&&<input type="checkbox" aria-label={'选择 '+file.name} checked={batch.includes(file.relPath)} disabled={batch.length>=50&&!batch.includes(file.relPath)} onChange={e=>pick(e.target.checked?[...batch,file.relPath]:batch.filter(x=>x!==file.relPath))}/>}
                      <button
                        type="button"
                        className="inline-flex flex-1 min-w-0 break-all items-center gap-1.5 text-left cursor-pointer hover:text-[var(--accent)] transition-colors"
                        onClick={() => {
                          setError('');
                          if (file.isDir) {
                            setSub(file.relPath);
                            setPreview(null);
                          } else setPreview(file);
                        }}
                      >
                        {file.isDir ? (
                          <Folder className="w-4 h-4 text-[var(--accent)] shrink-0" />
                        ) : (
                          <FileText className="w-4 h-4 text-[var(--fg-2)] shrink-0" />
                        )}
                        <span>{file.name}</span>
                      </button>
                      {!file.isDir && info.share.allowDownload && (
                        <a href={raw(file, true)}>下载</a>
                      )}
                    </div>
                  ))}
                  {!items.length && !loading && (
                    <p className="p-6 text-sm">此目录为空</p>
                  )}
                </div>
              </>
            )}
            {preview && (
              <section className="space-y-3">
                <div className="flex justify-between text-sm">
                  <span>{preview.name}</span>
                  {info.share.allowDownload && (
                    <a href={raw(preview, true)}>下载文件</a>
                  )}
                </div>
                {preview.kind === 'image' ? (
                  <img
                    src={raw(preview)}
                    alt={preview.name}
                    className="max-h-[70vh] mx-auto"
                  />
                ) : preview.kind === 'video' ? (
                  <div className="h-[72vh] min-h-[360px] flex flex-col">
                    <Suspense
                      fallback={
                        <div className="flex-1 grid place-items-center rounded-xl bg-[#07090e] text-xs text-slate-300">
                          正在加载视频播放器…
                        </div>
                      }
                    >
                      <VideoPlayer
                        item={{
                          id: preview.relPath || preview.name,
                          mount: 'share',
                          name: preview.name,
                          kind: 'vid',
                          cat: 'vid',
                          size: '',
                          mtime: '',
                          perm: '',
                          folder: '',
                          rawUrl: raw(preview),
                        }}
                        srcUrl={raw(preview)}
                        siblings={sharedSiblings}
                        onSelectSibling={(next) => {
                          const found = items.find((it) => (it.relPath || it.name) === next.id);
                          if (found) setPreview(found);
                        }}
                      />
                    </Suspense>
                  </div>
                ) : preview.kind === 'pdf' ? (
                  <div className="rounded-xl border border-[var(--border)] overflow-hidden bg-[var(--surface)]">
                    <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-2 border-b border-[var(--border)] bg-[var(--surface-2)] text-xs">
                      <div className="flex flex-wrap items-center gap-2 min-w-0">
                        <FileText className="w-4 h-4 text-[var(--accent)] shrink-0" />
                        <span className="font-medium text-[var(--fg)]">PDF 预览</span>
                        <span className="text-[11px] text-[var(--fg-3)]">
                          如手机浏览器仅显示第 1 页，请点击“在新窗口打开”查看完整 PDF
                        </span>
                      </div>
                      <a
                        href={raw(preview)}
                        target="_blank"
                        rel="noopener noreferrer"
                        className="inline-flex items-center gap-1.5 h-7 px-2.5 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-[var(--fg)] hover:bg-[var(--hover)] font-medium shrink-0 transition-colors"
                      >
                        <ExternalLink className="w-3.5 h-3.5" /> 在新窗口打开
                      </a>
                    </div>
                    <iframe
                      src={raw(preview)}
                      title={preview.name}
                      className="w-full h-[75vh] border-0 bg-white block"
                    />
                  </div>
                ) : isSharedDocx ? (
                  <div className="h-[75vh] min-h-[420px] flex flex-col">
                    <Suspense
                      fallback={
                        <div className="flex-1 grid place-items-center rounded-[14px] border border-[var(--border)] bg-[var(--surface)] text-xs text-[var(--fg-2)]">
                          正在加载 Word 预览器…
                        </div>
                      }
                    >
                      <DocxPreview url={raw(preview)} name={preview.name} />
                    </Suspense>
                  </div>
                ) : isSharedXlsx ? (
                  <div className="h-[75vh] min-h-[420px] flex flex-col">
                    <Suspense
                      fallback={
                        <div className="flex-1 grid place-items-center rounded-[14px] border border-[var(--border)] bg-[var(--surface)] text-xs text-[var(--fg-2)]">
                          正在加载 Excel 预览器…
                        </div>
                      }
                    >
                      <XlsxPreview url={raw(preview)} name={preview.name} />
                    </Suspense>
                  </div>
                ) : isSharedPptx ? (
                  <div className="h-[75vh] min-h-[420px] flex flex-col">
                    <Suspense
                      fallback={
                        <div className="flex-1 grid place-items-center rounded-[14px] border border-[var(--border)] bg-[var(--surface)] text-xs text-[var(--fg-2)]">
                          正在加载 PowerPoint 预览器…
                        </div>
                      }
                    >
                      <PptxPreview url={raw(preview)} name={preview.name} />
                    </Suspense>
                  </div>
                ) : isSharedDxf ? (
                  <div className="h-[75vh] min-h-[420px] flex flex-col">
                    <Suspense
                      fallback={
                        <div className="flex-1 grid place-items-center rounded-[14px] border border-[var(--border)] bg-[var(--surface)] text-xs text-[var(--fg-2)]">
                          正在加载 CAD 预览器…
                        </div>
                      }
                    >
                      <DxfPreview url={raw(preview)} name={preview.name} />
                    </Suspense>
                  </div>
                ) : preview.kind === 'audio' ? (
                  <Suspense
                    fallback={
                      <div className="py-12 text-center text-xs text-[var(--fg-2)]">
                        正在加载音频播放器…
                      </div>
                    }
                  >
                    <AudioPlayer
                      item={{
                        id: preview.relPath || preview.name,
                        mount: 'share',
                        name: preview.name,
                        kind: 'audio',
                        cat: 'audio',
                        size: '',
                        mtime: '',
                        perm: '',
                        folder: '',
                        rawUrl: raw(preview),
                      }}
                      srcUrl={raw(preview)}
                      siblings={sharedSiblings}
                      onSelectSibling={(next) => {
                        const found = items.find((it) => (it.relPath || it.name) === next.id);
                        if (found) setPreview(found);
                      }}
                    />
                  </Suspense>
                ) : preview.kind === 'code' ||
                  isSharedMarkdown ||
                  /^(txt|json|ya?ml|conf|log)$/i.test(previewExt) ? (
                  isSharedMarkdown ? (
                    <article
                      className="markdown-body rounded-xl bg-[var(--surface)] p-6"
                      dangerouslySetInnerHTML={{
                        __html: renderedMarkdown,
                      }}
                    />
                  ) : (
                    <pre className="bg-[var(--code-bg)] text-slate-200 p-4 rounded-[14px] text-sm overflow-auto whitespace-pre-wrap">
                      {text}
                    </pre>
                  )
                ) : (
                  <p className="text-sm text-[var(--fg-2)]">
                    此文件格式请下载后查看。
                  </p>
                )}
              </section>
            )}
          </>
        )}
      </div>
    </main>
  );
}
