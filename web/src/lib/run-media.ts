export type MediaKind = 'image' | 'audio' | 'video' | 'pdf' | 'text' | 'other'

const mediaPath = /(?:^|\/)\.saker\/media\/([A-Za-z0-9._-]+)\s*$/

export function mediaPathName(text?: string | null): string {
  if (!text) return ''
  const match = mediaPath.exec(text.trim())
  const name = match?.[1] ?? ''
  if (!name || name === '.' || name === '..') return ''
  return name
}

export function mediaKind(name: string): MediaKind {
  const dot = name.lastIndexOf('.')
  const ext = dot >= 0 ? name.slice(dot + 1).toLowerCase() : ''
  switch (ext) {
    case 'png':
    case 'jpg':
    case 'jpeg':
    case 'gif':
    case 'webp':
    case 'bmp':
    case 'tiff':
    case 'svg':
      return 'image'
    case 'mp3':
    case 'wav':
    case 'ogg':
    case 'm4a':
      return 'audio'
    case 'mp4':
    case 'webm':
      return 'video'
    case 'pdf':
      return 'pdf'
    case 'txt':
    case 'json':
    case 'html':
    case 'xml':
      return 'text'
    default:
      return 'other'
  }
}

export function mediaKindLabel(kind: MediaKind): string {
  switch (kind) {
    case 'image':
      return '图片'
    case 'audio':
      return '音频'
    case 'video':
      return '视频'
    case 'pdf':
      return 'PDF'
    case 'text':
      return '文本'
    default:
      return '文件'
  }
}
