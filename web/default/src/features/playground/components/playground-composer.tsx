/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  ArrowUp,
  Brain,
  Camera,
  Check,
  Code2,
  FileJson,
  FileText,
  Film,
  Globe,
  ImageIcon,
  Link2,
  MessageSquare,
  Mic,
  MicOff,
  Monitor,
  Music,
  Paperclip,
  Plus,
  Square,
  Wrench,
  X,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { cn } from '@/lib/utils'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Input } from '@/components/ui/input'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
import {
  DEDICATED_IMAGE_SIZES,
  GEMINI_IMAGE_RESOLUTIONS,
  IMAGE_ASPECT_RATIOS,
  THINKING_EFFORT_OPTIONS,
} from '../constants'
import {
  captureVideoFrameToAttachment,
  createRemoteImageAttachment,
  fileToPlaygroundAttachment,
  formatFileSize,
} from '../lib/media-utils'
import { resolveEffectiveRequestMode } from '../lib/model-capabilities'
import { usePlaygroundStore } from '../store/use-playground-store'
import type {
  ModelCapabilities,
  PlaygroundAttachment,
  SessionConfig,
} from '../types'
import { CameraCaptureDialog } from './camera-capture-dialog'

interface BrowserSpeechRecognitionEvent {
  results: ArrayLike<{
    isFinal?: boolean
    0?: { transcript?: string }
  }>
}

interface BrowserSpeechRecognition {
  continuous: boolean
  interimResults: boolean
  lang: string
  onresult: ((ev: BrowserSpeechRecognitionEvent) => void) | null
  onerror: (() => void) | null
  onend: (() => void) | null
  start: () => void
  stop: () => void
}

type SpeechRecognitionCtor = new () => BrowserSpeechRecognition

function getSpeechRecognitionCtor(): SpeechRecognitionCtor | null {
  if (typeof window === 'undefined') return null
  const w = window as unknown as {
    SpeechRecognition?: SpeechRecognitionCtor
    webkitSpeechRecognition?: SpeechRecognitionCtor
  }
  return w.SpeechRecognition ?? w.webkitSpeechRecognition ?? null
}

interface PlaygroundComposerProps {
  sessionId: string
  config: SessionConfig
  capabilities: ModelCapabilities
  isGenerating: boolean
  isLoadingSession?: boolean
  draftText: string
  onDraftTextChange: (text: string) => void
  onSend: (text: string, attachments: PlaygroundAttachment[]) => void
  onStop: () => void
  onUpdateConfig: (
    updater:
      | Partial<SessionConfig>
      | ((prev: SessionConfig) => SessionConfig)
  ) => void
  onRequestImageModelSwitch: () => void
}

export function PlaygroundComposer({
  sessionId,
  config,
  capabilities,
  isGenerating,
  isLoadingSession = false,
  draftText,
  onDraftTextChange,
  onSend,
  onStop,
  onUpdateConfig,
  onRequestImageModelSwitch,
}: PlaygroundComposerProps) {
  const { t, i18n } = useTranslation()
  const openStudioSettings = usePlaygroundStore((s) => s.openStudioSettings)
  const pendingComposerAttachments = usePlaygroundStore(
    (s) => s.pendingComposerAttachments
  )
  const consumeComposerAttachments = usePlaygroundStore(
    (s) => s.consumeComposerAttachments
  )

  const [attachmentsBySession, setAttachmentsBySession] = useState<
    Record<string, PlaygroundAttachment[]>
  >({})
  const attachments = useMemo(
    () => attachmentsBySession[sessionId] ?? [],
    [attachmentsBySession, sessionId]
  )
  const setSessionAttachments = useCallback(
    (
      targetSessionId: string,
      updater:
        | PlaygroundAttachment[]
        | ((prev: PlaygroundAttachment[]) => PlaygroundAttachment[])
    ) => {
      setAttachmentsBySession((prev) => {
        const current = prev[targetSessionId] ?? []
        const nextList =
          typeof updater === 'function' ? updater(current) : updater
        if (nextList.length === 0) {
          if (!(targetSessionId in prev)) return prev
          const next = { ...prev }
          delete next[targetSessionId]
          return next
        }
        return { ...prev, [targetSessionId]: nextList }
      })
    },
    []
  )
  const [isDragging, setIsDragging] = useState(false)
  const [cameraOpen, setCameraOpen] = useState(false)
  const [urlDialogOpen, setUrlDialogOpen] = useState(false)
  const [imageUrlInput, setImageUrlInput] = useState('')
  const [isListening, setIsListening] = useState(false)

  const textareaRef = useRef<HTMLTextAreaElement>(null)
  const fileInputRef = useRef<HTMLInputElement>(null)
  const recognitionRef = useRef<BrowserSpeechRecognition | null>(null)
  const isComposingRef = useRef(false)
  const draftTextRef = useRef(draftText)
  draftTextRef.current = draftText

  // NOTE: Stop active voice dictation on session switch so speech cannot write into another chat.
  useEffect(() => {
    recognitionRef.current?.stop()
    setIsListening(false)
  }, [sessionId])

  const speechSupported = useMemo(
    () => Boolean(getSpeechRecognitionCtor()),
    []
  )
  const screenCaptureSupported = useMemo(
    () =>
      typeof navigator !== 'undefined' &&
      Boolean(navigator.mediaDevices?.getDisplayMedia),
    []
  )

  // Pull any "Edit / Remix" images queued from the gallery into composer attachments
  useEffect(() => {
    if (pendingComposerAttachments.length > 0) {
      const queued = consumeComposerAttachments()
      if (queued.length > 0) {
        setSessionAttachments(sessionId, (prev) => [...prev, ...queued])
        textareaRef.current?.focus()
      }
    }
  }, [
    pendingComposerAttachments,
    consumeComposerAttachments,
    sessionId,
    setSessionAttachments,
  ])

  // Auto-resize textarea height cleanly
  useEffect(() => {
    const el = textareaRef.current
    if (!el) return
    el.style.height = 'auto'
    el.style.height = `${Math.min(el.scrollHeight, 220)}px`
  }, [draftText])

  // Stop speech recognition on unmount
  useEffect(() => {
    return () => {
      recognitionRef.current?.stop()
    }
  }, [])

  const addFiles = useCallback(
    async (files: FileList | File[]) => {
      const targetSessionId = sessionId
      const list = Array.from(files)
      if (list.length === 0) return

      const added: PlaygroundAttachment[] = []
      for (const file of list) {
        try {
          const att = await fileToPlaygroundAttachment(file)
          added.push(att)
        } catch (err: unknown) {
          toast.error(
            err instanceof Error ? err.message : 'Failed to attach file'
          )
        }
      }
      if (added.length > 0) {
        setSessionAttachments(targetSessionId, (prev) => [...prev, ...added])
      }
    },
    [sessionId, setSessionAttachments]
  )

  const removeAttachment = (id: string) => {
    setSessionAttachments(sessionId, (prev) => prev.filter((a) => a.id !== id))
  }

  const handleScreenCapture = async () => {
    const targetSessionId = sessionId
    if (!navigator.mediaDevices?.getDisplayMedia) {
      toast.error(t('Screen capture is not supported in this browser'))
      return
    }
    let stream: MediaStream | null = null
    try {
      stream = await navigator.mediaDevices.getDisplayMedia({
        video: true,
        audio: false,
      })
      const video = document.createElement('video')
      video.srcObject = stream
      video.muted = true
      video.playsInline = true
      const waitForFrame = new Promise<void>((resolve) => {
        if (video.readyState >= 2 && video.videoWidth > 0) {
          resolve()
          return
        }
        const onReady = () => {
          video.removeEventListener('loadeddata', onReady)
          video.removeEventListener('loadedmetadata', onReady)
          resolve()
        }
        video.addEventListener('loadeddata', onReady, { once: true })
        video.addEventListener('loadedmetadata', onReady, { once: true })
        setTimeout(onReady, 1500)
      })
      await video.play()
      await waitForFrame
      await new Promise((resolve) => requestAnimationFrame(() => resolve(undefined)))
      const att = captureVideoFrameToAttachment(
        video,
        `screenshot-${Date.now()}.jpg`
      )
      setSessionAttachments(targetSessionId, (prev) => [...prev, att])
    } catch (err: unknown) {
      if (err instanceof DOMException && err.name === 'AbortError') return
      if (err instanceof DOMException && err.name === 'NotAllowedError') return
      toast.error(t('Failed to capture screen'))
    } finally {
      stream?.getTracks().forEach((track) => track.stop())
    }
  }

  const handleAddImageUrl = () => {
    const trimmed = imageUrlInput.trim()
    if (!trimmed) return
    if (!/^https?:\/\//i.test(trimmed)) {
      toast.error(t('Please enter a valid http(s) image URL'))
      return
    }
    setSessionAttachments(sessionId, (prev) => [
      ...prev,
      createRemoteImageAttachment(trimmed),
    ])
    setImageUrlInput('')
    setUrlDialogOpen(false)
  }

  const toggleVoiceInput = () => {
    const Ctor = getSpeechRecognitionCtor()
    if (!Ctor) return

    if (isListening) {
      recognitionRef.current?.stop()
      setIsListening(false)
      return
    }

    const recognition = new Ctor()
    recognition.continuous = false
    recognition.interimResults = false
    recognition.lang = i18n.language || navigator.language || 'en-US'
    recognition.onresult = (event) => {
      const parts: string[] = []
      for (let i = 0; i < event.results.length; i++) {
        const transcript = event.results[i]?.[0]?.transcript
        if (transcript) parts.push(transcript)
      }
      const spoken = parts.join(' ').trim()
      if (spoken) {
        const currentDraft = draftTextRef.current
        onDraftTextChange(currentDraft ? `${currentDraft} ${spoken}` : spoken)
      }
    }
    recognition.onerror = () => setIsListening(false)
    recognition.onend = () => setIsListening(false)
    recognitionRef.current = recognition
    setIsListening(true)
    recognition.start()
  }

  const handleSubmit = () => {
    if (isGenerating) {
      onStop()
      return
    }
    if (isLoadingSession) return
    if (!draftText.trim() && attachments.length === 0) return
    const currentText = draftText
    const currentAttachments = attachments
    onDraftTextChange('')
    setSessionAttachments(sessionId, [])
    onSend(currentText, currentAttachments)
  }

  const handlePaste = (e: React.ClipboardEvent<HTMLTextAreaElement>) => {
    const files: File[] = []
    for (const item of Array.from(e.clipboardData.items)) {
      if (item.kind === 'file') {
        const file = item.getAsFile()
        if (file) files.push(file)
      }
    }
    if (files.length > 0) {
      e.preventDefault()
      void addFiles(files)
    }
  }

  const handleDrop = (e: React.DragEvent<HTMLDivElement>) => {
    e.preventDefault()
    setIsDragging(false)
    if (e.dataTransfer.files?.length > 0) {
      void addFiles(e.dataTransfer.files)
    }
  }

  const effectiveMode = resolveEffectiveRequestMode(
    capabilities,
    config.requestMode
  )
  const isImageApiMode = effectiveMode === 'image'
  const showImageSettingsPopover =
    isImageApiMode || capabilities.supportsNativeImageOutput

  const hasImageAttachments = attachments.some((a) => a.kind === 'image')
  const isDedicatedEditMode = isImageApiMode && hasImageAttachments
  const activeFunctionsCount = config.tools.functions.filter(
    (f) => f.enabled && f.name.trim()
  ).length

  const thinkingLabel = (() => {
    if (config.thinking.mode === 'off') return t('Think: Off')
    if (config.thinking.mode === 'effort') {
      return `${t('Effort')}: ${config.thinking.effort}`
    }
    if (config.thinking.mode === 'budget') {
      return `${t('Think')}: ${Math.round(config.thinking.budget / 1024)}K`
    }
    return t('Effort')
  })()

  const canSend = Boolean(draftText.trim() || attachments.length > 0)

  return (
    <div className='bg-background/95 shrink-0 px-3 pt-2 pb-3 sm:px-4 sm:pb-4'>
      <div className='mx-auto w-full max-w-3xl'>
        <div
          onDragOver={(e) => {
            e.preventDefault()
            setIsDragging(true)
          }}
          onDragLeave={(e) => {
            if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
              setIsDragging(false)
            }
          }}
          onDrop={handleDrop}
          className={cn(
            'border-border/80 bg-card focus-within:border-primary/50 focus-within:ring-primary/15 relative rounded-3xl border shadow-xs transition-all focus-within:ring-2',
            isDragging && 'border-primary bg-primary/5 ring-primary/20 ring-2'
          )}
        >
          {/* Hidden file picker */}
          <input
            ref={fileInputRef}
            type='file'
            multiple
            accept='image/*,audio/*,video/*,application/pdf,.txt,.md,.json,.csv,.py,.ts,.tsx,.js,.go,.html,.css'
            className='hidden'
            onChange={(e) => {
              if (e.target.files) {
                void addFiles(e.target.files)
              }
              e.target.value = ''
            }}
          />

          {/* Attachment preview strip */}
          {attachments.length > 0 && (
            <div className='flex flex-wrap items-center gap-2 px-4 pt-3 pb-1'>
              {attachments.map((att) => (
                <div
                  key={att.id}
                  className='border-border/70 bg-muted/40 group relative flex items-center gap-2 rounded-xl border p-1.5 pr-7 text-xs'
                >
                  {att.kind === 'image' ? (
                    <img
                      src={att.dataUrl}
                      alt={att.name}
                      className='size-10 rounded-lg object-cover'
                    />
                  ) : (
                    <div className='bg-background flex size-10 items-center justify-center rounded-lg'>
                      {att.kind === 'audio' ? (
                        <Music className='text-primary size-4' />
                      ) : att.kind === 'video' ? (
                        <Film className='text-primary size-4' />
                      ) : (
                        <FileText className='text-primary size-4' />
                      )}
                    </div>
                  )}
                  <div className='max-w-[120px] min-w-0'>
                    <div className='truncate font-medium'>{att.name}</div>
                    {att.size > 0 && (
                      <div className='text-muted-foreground text-[10px]'>
                        {formatFileSize(att.size)}
                      </div>
                    )}
                  </div>
                  <button
                    type='button'
                    onClick={() => removeAttachment(att.id)}
                    aria-label={t('Remove attachment')}
                    className='bg-background/90 text-muted-foreground hover:text-destructive absolute top-1 right-1 flex size-5 items-center justify-center rounded-full border shadow-xs'
                  >
                    <X className='size-3' />
                  </button>
                </div>
              ))}

              {isDedicatedEditMode && (
                <Badge
                  variant='secondary'
                  className='h-6 gap-1 rounded-full text-[11px]'
                >
                  <ImageIcon className='size-3' />
                  {t('Image Edit Mode')}
                </Badge>
              )}
            </div>
          )}

          {/* Main textarea */}
          <div className='px-4 pt-3 pb-1'>
            <textarea
              ref={textareaRef}
              value={draftText}
              onChange={(e) => onDraftTextChange(e.target.value)}
              onPaste={handlePaste}
              onCompositionStart={() => {
                isComposingRef.current = true
              }}
              onCompositionEnd={() => {
                isComposingRef.current = false
              }}
              onKeyDown={(e) => {
                if (
                  e.key === 'Enter' &&
                  !e.shiftKey &&
                  !isComposingRef.current
                ) {
                  e.preventDefault()
                  handleSubmit()
                }
              }}
              rows={1}
              placeholder={
                isImageApiMode
                  ? hasImageAttachments
                    ? t('Describe how to edit the attached image...')
                    : t('Describe the image you want to generate...')
                  : t('Ask anything...')
              }
              className='placeholder:text-muted-foreground max-h-[220px] min-h-[28px] w-full resize-none bg-transparent text-sm leading-relaxed outline-none'
            />
          </div>

          {/* Bottom quick tools bar */}
          <div className='flex flex-wrap items-center justify-between gap-2 px-2.5 pt-1 pb-2.5'>
            <div className='flex flex-wrap items-center gap-1'>
              {/* Plus / Attach menu */}
              <DropdownMenu>
                <DropdownMenuTrigger
                  render={
                    <Button
                      type='button'
                      variant='ghost'
                      size='icon-sm'
                      aria-label={t('Attach files or media')}
                      className='text-muted-foreground hover:text-foreground size-8 rounded-full'
                    />
                  }
                >
                  <Plus className='size-4' />
                </DropdownMenuTrigger>
                <DropdownMenuContent align='start' className='w-52'>
                  <DropdownMenuItem
                    onClick={() => fileInputRef.current?.click()}
                  >
                    <Paperclip className='size-4' />
                    <span>{t('Upload files')}</span>
                  </DropdownMenuItem>
                  <DropdownMenuItem onClick={() => setCameraOpen(true)}>
                    <Camera className='size-4' />
                    <span>{t('Take a photo')}</span>
                  </DropdownMenuItem>
                  {screenCaptureSupported && (
                    <DropdownMenuItem onClick={handleScreenCapture}>
                      <Monitor className='size-4' />
                      <span>{t('Capture screen')}</span>
                    </DropdownMenuItem>
                  )}
                  <DropdownMenuSeparator />
                  <DropdownMenuItem onClick={() => setUrlDialogOpen(true)}>
                    <Link2 className='size-4' />
                    <span>{t('Add image URL')}</span>
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>

              {/* Image URL dialog */}
              <Dialog open={urlDialogOpen} onOpenChange={setUrlDialogOpen}>
                <DialogContent className='sm:max-w-md'>
                  <DialogHeader>
                    <DialogTitle>{t('Attach Image from URL')}</DialogTitle>
                  </DialogHeader>
                  <Input
                    autoFocus
                    value={imageUrlInput}
                    onChange={(e) => setImageUrlInput(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter') {
                        e.preventDefault()
                        handleAddImageUrl()
                      }
                    }}
                    placeholder='https://...'
                    className='h-9 text-sm'
                  />
                  <DialogFooter>
                    <Button
                      type='button'
                      variant='outline'
                      size='sm'
                      onClick={() => setUrlDialogOpen(false)}
                    >
                      {t('Cancel')}
                    </Button>
                    <Button
                      type='button'
                      size='sm'
                      onClick={handleAddImageUrl}
                    >
                      {t('Add')}
                    </Button>
                  </DialogFooter>
                </DialogContent>
              </Dialog>

              {/* Dual-mode Chat / Image API toggle */}
              {capabilities.supportsDualMode && (
                <div
                  role='group'
                  aria-label={t('API Mode')}
                  className='bg-muted/70 inline-flex h-7 items-center rounded-full p-0.5'
                >
                  <button
                    type='button'
                    disabled={isGenerating}
                    onClick={() => onUpdateConfig({ requestMode: 'chat' })}
                    className={cn(
                      'inline-flex h-6 items-center gap-1 rounded-full px-2 text-xs font-medium transition-colors',
                      !isImageApiMode
                        ? 'bg-background text-foreground shadow-2xs'
                        : 'text-muted-foreground hover:text-foreground'
                    )}
                  >
                    <MessageSquare className='size-3' />
                    <span className='hidden sm:inline'>{t('Chat')}</span>
                  </button>
                  <button
                    type='button'
                    disabled={isGenerating}
                    onClick={() => onUpdateConfig({ requestMode: 'image' })}
                    className={cn(
                      'inline-flex h-6 items-center gap-1 rounded-full px-2 text-xs font-medium transition-colors',
                      isImageApiMode
                        ? 'bg-background text-foreground shadow-2xs'
                        : 'text-muted-foreground hover:text-foreground'
                    )}
                  >
                    <ImageIcon className='size-3' />
                    <span className='hidden sm:inline'>{t('Image')}</span>
                  </button>
                </div>
              )}

              {/* Image mode controls or switcher pill */}
              {showImageSettingsPopover ? (
                <Popover>
                  <PopoverTrigger
                    render={
                      <Button
                        type='button'
                        variant='secondary'
                        size='sm'
                        className='h-7 gap-1.5 rounded-full px-2.5 text-xs font-normal'
                      />
                    }
                  >
                    <ImageIcon className='text-primary size-3.5' />
                    <span>
                      {!isImageApiMode && capabilities.supportsNativeImageOutput
                        ? `${config.imageConfig.aspectRatio} · ${config.imageConfig.imageSize}`
                        : `${!config.imageConfig.size.trim() || config.imageConfig.size === 'auto' ? t('Auto') : config.imageConfig.size}${config.imageConfig.n > 1 ? ` ×${config.imageConfig.n}` : ''}`}
                    </span>
                  </PopoverTrigger>
                  <PopoverContent align='start' className='w-64 p-2.5'>
                    {!isImageApiMode &&
                    capabilities.supportsNativeImageOutput ? (
                      <div className='space-y-2'>
                        <div className='text-muted-foreground px-1 text-[11px] font-medium'>
                          {t('Aspect Ratio')}
                        </div>
                        <div className='flex flex-wrap gap-1'>
                          {IMAGE_ASPECT_RATIOS.map((ratio) => (
                            <button
                              key={ratio}
                              type='button'
                              onClick={() =>
                                onUpdateConfig((prev) => ({
                                  ...prev,
                                  imageConfig: {
                                    ...prev.imageConfig,
                                    aspectRatio: ratio,
                                  },
                                }))
                              }
                              className={cn(
                                'rounded-md px-2 py-1 text-xs transition-colors',
                                config.imageConfig.aspectRatio === ratio
                                  ? 'bg-primary text-primary-foreground'
                                  : 'bg-muted hover:bg-accent'
                              )}
                            >
                              {ratio}
                            </button>
                          ))}
                        </div>
                        <div className='text-muted-foreground px-1 pt-1 text-[11px] font-medium'>
                          {t('Resolution')}
                        </div>
                        <div className='flex gap-1'>
                          {GEMINI_IMAGE_RESOLUTIONS.map((res) => (
                            <button
                              key={res}
                              type='button'
                              onClick={() =>
                                onUpdateConfig((prev) => ({
                                  ...prev,
                                  imageConfig: {
                                    ...prev.imageConfig,
                                    imageSize: res,
                                  },
                                }))
                              }
                              className={cn(
                                'flex-1 rounded-md py-1 text-xs transition-colors',
                                config.imageConfig.imageSize === res
                                  ? 'bg-primary text-primary-foreground'
                                  : 'bg-muted hover:bg-accent'
                              )}
                            >
                              {res}
                            </button>
                          ))}
                        </div>
                      </div>
                    ) : (
                      <div className='space-y-2'>
                        <div className='text-muted-foreground px-1 text-[11px] font-medium'>
                          {t('Size')}
                        </div>
                        <div className='flex flex-wrap gap-1'>
                          {DEDICATED_IMAGE_SIZES.map((sz) => (
                            <button
                              key={sz}
                              type='button'
                              onClick={() =>
                                onUpdateConfig((prev) => ({
                                  ...prev,
                                  imageConfig: {
                                    ...prev.imageConfig,
                                    size: sz,
                                  },
                                }))
                              }
                              className={cn(
                                'rounded-md px-2 py-1 text-xs transition-colors',
                                config.imageConfig.size === sz
                                  ? 'bg-primary text-primary-foreground'
                                  : 'bg-muted hover:bg-accent'
                              )}
                            >
                              {sz === 'auto' ? t('Auto') : sz}
                            </button>
                          ))}
                        </div>
                        <Input
                          value={
                            config.imageConfig.size === 'auto'
                              ? ''
                              : config.imageConfig.size
                          }
                          onChange={(e) =>
                            onUpdateConfig((prev) => ({
                              ...prev,
                              imageConfig: {
                                ...prev.imageConfig,
                                size: e.target.value || 'auto',
                              },
                            }))
                          }
                          onBlur={(e) => {
                            const trimmed = e.target.value.trim()
                            onUpdateConfig((prev) => ({
                              ...prev,
                              imageConfig: {
                                ...prev.imageConfig,
                                size: trimmed || 'auto',
                              },
                            }))
                          }}
                          placeholder={t('Custom size, e.g. 2048x2048 or 2K')}
                          className='h-7 font-mono text-xs'
                        />
                        <div className='text-muted-foreground px-1 pt-1 text-[11px] font-medium'>
                          {t('Image Count')}
                        </div>
                        <div className='flex gap-1'>
                          {[1, 2, 3, 4].map((n) => (
                            <button
                              key={n}
                              type='button'
                              onClick={() =>
                                onUpdateConfig((prev) => ({
                                  ...prev,
                                  imageConfig: { ...prev.imageConfig, n },
                                }))
                              }
                              className={cn(
                                'flex-1 rounded-md py-1 text-xs transition-colors',
                                config.imageConfig.n === n
                                  ? 'bg-primary text-primary-foreground'
                                  : 'bg-muted hover:bg-accent'
                              )}
                            >
                              {n}
                            </button>
                          ))}
                        </div>
                      </div>
                    )}
                  </PopoverContent>
                </Popover>
              ) : !capabilities.supportsDualMode ? (
                <Button
                  type='button'
                  variant='ghost'
                  size='sm'
                  onClick={onRequestImageModelSwitch}
                  className='text-muted-foreground hover:text-foreground h-7 gap-1.5 rounded-full px-2.5 text-xs font-normal'
                >
                  <ImageIcon className='size-3.5' />
                  <span className='hidden sm:inline'>{t('Create image')}</span>
                </Button>
              ) : null}

              {/* Search pill (chat models) */}
              {!isImageApiMode && (
                <Button
                  type='button'
                  variant={config.tools.webSearch ? 'secondary' : 'ghost'}
                  size='sm'
                  onClick={() =>
                    onUpdateConfig((prev) => ({
                      ...prev,
                      tools: {
                        ...prev.tools,
                        webSearch: !prev.tools.webSearch,
                      },
                    }))
                  }
                  className={cn(
                    'h-7 gap-1.5 rounded-full px-2.5 text-xs font-normal',
                    config.tools.webSearch
                      ? 'text-primary'
                      : 'text-muted-foreground hover:text-foreground'
                  )}
                >
                  <Globe className='size-3.5' />
                  <span className='hidden sm:inline'>{t('Search')}</span>
                </Button>
              )}

              {/* Thinking / Effort quick pill */}
              {!isImageApiMode && (
                <DropdownMenu>
                  <DropdownMenuTrigger
                    render={
                      <Button
                        type='button'
                        variant={
                          config.thinking.mode !== 'default'
                            ? 'secondary'
                            : 'ghost'
                        }
                        size='sm'
                        className={cn(
                          'h-7 gap-1.5 rounded-full px-2.5 text-xs font-normal',
                          config.thinking.mode !== 'default'
                            ? 'text-primary'
                            : 'text-muted-foreground hover:text-foreground'
                        )}
                      />
                    }
                  >
                    <Brain className='size-3.5' />
                    <span className='hidden sm:inline'>{thinkingLabel}</span>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align='start' className='w-48'>
                    <DropdownMenuItem
                      onClick={() =>
                        onUpdateConfig((prev) => ({
                          ...prev,
                          thinking: { ...prev.thinking, mode: 'default' },
                        }))
                      }
                      className='flex items-center justify-between'
                    >
                      <span>{t('Default')}</span>
                      {config.thinking.mode === 'default' && (
                        <Check className='text-primary size-3.5' />
                      )}
                    </DropdownMenuItem>
                    <DropdownMenuItem
                      onClick={() =>
                        onUpdateConfig((prev) => ({
                          ...prev,
                          thinking: { ...prev.thinking, mode: 'off' },
                        }))
                      }
                      className='flex items-center justify-between'
                    >
                      <span>{t('Off')}</span>
                      {config.thinking.mode === 'off' && (
                        <Check className='text-primary size-3.5' />
                      )}
                    </DropdownMenuItem>
                    <DropdownMenuSeparator />
                    {THINKING_EFFORT_OPTIONS.map((level) => {
                      const isSelected =
                        config.thinking.mode === 'effort' &&
                        config.thinking.effort === level
                      return (
                        <DropdownMenuItem
                          key={level}
                          onClick={() =>
                            onUpdateConfig((prev) => ({
                              ...prev,
                              thinking: {
                                ...prev.thinking,
                                mode: 'effort',
                                effort: level,
                              },
                            }))
                          }
                          className='flex items-center justify-between'
                        >
                          <span>
                            {t('Effort')}: {level}
                          </span>
                          {isSelected && (
                            <Check className='text-primary size-3.5' />
                          )}
                        </DropdownMenuItem>
                      )
                    })}
                    <DropdownMenuSeparator />
                    <DropdownMenuItem
                      onClick={() => openStudioSettings('thinking')}
                      className='flex items-center justify-between'
                    >
                      <span>{t('Custom Budget...')}</span>
                      {config.thinking.mode === 'budget' && (
                        <Check className='text-primary size-3.5' />
                      )}
                    </DropdownMenuItem>
                  </DropdownMenuContent>
                </DropdownMenu>
              )}

              {/* Active Studio indicator chips */}
              {!isImageApiMode &&
                capabilities.supportsGoogleTools &&
                config.tools.codeExecution && (
                  <button
                    type='button'
                    onClick={() => openStudioSettings('tools')}
                    className='bg-secondary text-primary inline-flex h-7 items-center gap-1 rounded-full px-2.5 text-[11px] font-medium'
                  >
                    <Code2 className='size-3' />
                    <span>{t('Code')}</span>
                  </button>
                )}

              {!isImageApiMode &&
                config.structuredOutput.mode !== 'off' && (
                  <button
                    type='button'
                    onClick={() => openStudioSettings('tools')}
                    className='bg-secondary text-primary inline-flex h-7 items-center gap-1 rounded-full px-2.5 text-[11px] font-medium'
                  >
                    <FileJson className='size-3' />
                    <span>JSON</span>
                  </button>
                )}

              {!isImageApiMode &&
                activeFunctionsCount > 0 && (
                  <button
                    type='button'
                    onClick={() => openStudioSettings('tools')}
                    className='bg-secondary text-primary inline-flex h-7 items-center gap-1 rounded-full px-2.5 text-[11px] font-medium'
                  >
                    <Wrench className='size-3' />
                    <span>
                      {activeFunctionsCount} {t('tools')}
                    </span>
                  </button>
                )}
            </div>

            {/* Right controls: Voice + Send/Stop */}
            <div className='flex items-center gap-1'>
              {speechSupported && (
                <Button
                  type='button'
                  variant={isListening ? 'destructive' : 'ghost'}
                  size='icon-sm'
                  onClick={toggleVoiceInput}
                  aria-label={
                    isListening ? t('Stop voice input') : t('Voice input')
                  }
                  className='size-8 rounded-full'
                >
                  {isListening ? (
                    <MicOff className='size-4' />
                  ) : (
                    <Mic className='size-4' />
                  )}
                </Button>
              )}

              <Button
                type='button'
                size='icon-sm'
                variant={isGenerating ? 'destructive' : 'default'}
                disabled={!isGenerating && (!canSend || isLoadingSession)}
                onClick={handleSubmit}
                aria-label={isGenerating ? t('Stop generation') : t('Send')}
                className='size-8 rounded-full'
              >
                {isGenerating ? (
                  <Square className='size-3.5 fill-current' />
                ) : (
                  <ArrowUp className='size-4' />
                )}
              </Button>
            </div>
          </div>
        </div>
      </div>

      <CameraCaptureDialog
        open={cameraOpen}
        onOpenChange={setCameraOpen}
        onCapture={(att) =>
          setSessionAttachments(sessionId, (prev) => [...prev, att])
        }
      />
    </div>
  )
}
