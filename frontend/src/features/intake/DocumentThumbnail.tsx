import { useEffect, useState } from 'react'
import workerUrl from 'pdfjs-dist/build/pdf.worker.min.mjs?url'
import { fileIcon } from '../../shared/fileIcon'

// First-page PDF thumbnails, rendered locally by PDF.js (bundled worker, no network), once per sha256 per session.
// Only thumbnails: the full preview stays the browser's own PDF viewer (iframe).
const THUMB_BOX = 360 // CSS box is 140px tall and card-wide; ~2x keeps it sharp on HiDPI without rendering the whole page.
const MAX_CONCURRENT = 2

type Entry = { url?: string; promise: Promise<string>; users: number; abort: AbortController }
const thumbnails = new Map<string, Entry>()

let active = 0
const waiting: Array<() => void> = []
const acquireSlot = () => new Promise<void>((resolve) => {
  if (active < MAX_CONCURRENT) { active++; resolve() } else waiting.push(() => { active++; resolve() })
})
const releaseSlot = () => { active--; waiting.shift()?.() }

async function renderFirstPage(file: File, signal: AbortSignal) {
  await acquireSlot()
  try {
    signal.throwIfAborted()
    const pdfjs = await import('pdfjs-dist')
    pdfjs.GlobalWorkerOptions.workerSrc = workerUrl
    const task = pdfjs.getDocument({ data: new Uint8Array(await file.arrayBuffer()) })
    const cancel = () => { void task.destroy() }
    signal.addEventListener('abort', cancel)
    try {
      const page = await (await task.promise).getPage(1)
      const base = page.getViewport({ scale: 1 })
      const viewport = page.getViewport({ scale: THUMB_BOX / Math.max(base.width, base.height) })
      const canvas = document.createElement('canvas')
      canvas.width = Math.ceil(viewport.width)
      canvas.height = Math.ceil(viewport.height)
      await page.render({ canvas, viewport }).promise
      signal.throwIfAborted()
      const blob = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, 'image/png'))
      if (!blob) throw new Error('canvas vazio')
      return URL.createObjectURL(blob)
    } finally {
      signal.removeEventListener('abort', cancel)
      await task.destroy()
    }
  } finally {
    releaseSlot()
  }
}

function acquire(sha256: string, file: File) {
  let entry = thumbnails.get(sha256)
  if (!entry) {
    const abort = new AbortController()
    const promise = renderFirstPage(file, abort.signal)
    entry = { promise, users: 0, abort }
    const created = entry
    promise.then((url) => { created.url = url }, () => { if (thumbnails.get(sha256) === created) thumbnails.delete(sha256) })
    thumbnails.set(sha256, entry)
  }
  entry.users++
  return entry
}

// Nobody shows it anymore (file removed) and it isn't done: cancel the queued/running render. Finished ones stay cached.
function release(entry: Entry, sha256: string) {
  entry.users--
  if (entry.users === 0 && !entry.url) {
    entry.abort.abort()
    if (thumbnails.get(sha256) === entry) thumbnails.delete(sha256)
  }
}

export default function DocumentThumbnail({ file, sha256, previewUrl }: { file: File; sha256: string; previewUrl: string }) {
  const isPdf = file.type === 'application/pdf'
  const [state, setState] = useState<{ sha256: string; url?: string; failed?: boolean }>(() => ({ sha256, url: thumbnails.get(sha256)?.url }))

  useEffect(() => {
    if (!isPdf) return
    const entry = acquire(sha256, file)
    let live = true
    entry.promise.then((url) => { if (live) setState({ sha256, url }) }, () => { if (live) setState({ sha256, failed: true }) })
    // Deferred: moving a card between columns unmounts and remounts it in one commit; don't cancel a render it still wants.
    return () => { live = false; setTimeout(() => release(entry, sha256)) }
  }, [file, isPdf, sha256])

  const box = 'grid h-[140px] w-full grid-rows-[minmax(0,1fr)] place-items-center overflow-hidden rounded-md border border-border bg-white p-1'
  if (file.type.startsWith('image/')) return <span className={box}><img alt="" className="h-full w-full object-contain" src={previewUrl} /></span>
  const url = state.sha256 === sha256 ? state.url : undefined
  if (isPdf && url) return <span className={box}><img alt="" className="h-full w-full object-contain" src={url} /></span>
  if (isPdf && !(state.sha256 === sha256 && state.failed)) return <span aria-label="Gerando miniatura" className={`${box} animate-pulse bg-surface-muted`} />
  return <span className={`${box} bg-surface`}><img alt="" className="h-12 w-12 object-contain" src={fileIcon(file.name)} /></span>
}
