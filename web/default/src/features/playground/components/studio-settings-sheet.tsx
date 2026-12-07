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
import { type RefObject, useEffect, useMemo, useRef, useState } from 'react'
import { RotateCcw, X } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { ScrollArea } from '@/components/ui/scroll-area'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Separator } from '@/components/ui/separator'
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { Slider } from '@/components/ui/slider'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import {
  DEDICATED_IMAGE_QUALITIES,
  DEDICATED_IMAGE_SIZES,
  GEMINI_IMAGE_RESOLUTIONS,
  IMAGE_ASPECT_RATIOS,
} from '../constants'
import {
  formatContextLength,
  resolveEffectiveRequestMode,
} from '../lib/model-capabilities'
import { usePlaygroundStore } from '../store/use-playground-store'
import type {
  GroupOption,
  ModelCapabilities,
  ParameterEnabled,
  PlaygroundModelMeta,
  PlaygroundRequestMode,
  SessionConfig,
  ThinkingEffort,
  ThinkingMode,
} from '../types'
import { FunctionDeclarationsEditor } from './function-declarations-editor'
import { StructuredOutputEditor } from './structured-output-editor'

interface StudioSettingsSheetProps {
  sessionId: string
  config: SessionConfig
  groups: GroupOption[]
  modelMeta: PlaygroundModelMeta | null
  capabilities: ModelCapabilities
  isGenerating?: boolean
  onUpdateConfig: (
    updater:
      | Partial<SessionConfig>
      | ((prev: SessionConfig) => SessionConfig)
  ) => void
  onResetConfig: () => void
}

function ParamSliderRow({
  label,
  enabled,
  onToggle,
  value,
  min,
  max,
  step,
  onChange,
}: {
  label: string
  enabled: boolean
  onToggle: (checked: boolean) => void
  value: number
  min: number
  max: number
  step: number
  onChange: (next: number) => void
}) {
  const [draft, setDraft] = useState(String(value))
  const isFocusedRef = useRef(false)

  useEffect(() => {
    if (!isFocusedRef.current) {
      setDraft(String(value))
    }
  }, [value])

  const commitDraft = () => {
    const trimmed = draft.trim()
    const num = trimmed === '' ? Number.NaN : Number(trimmed)
    if (Number.isFinite(num)) {
      const clamped = Math.min(max, Math.max(min, num))
      onChange(clamped)
      setDraft(String(clamped))
    } else {
      setDraft(String(value))
    }
  }

  return (
    <div className='space-y-2'>
      <div className='flex items-center justify-between gap-2'>
        <div className='flex items-center gap-2'>
          <Switch size='sm' checked={enabled} onCheckedChange={onToggle} />
          <Label className='text-xs font-medium'>{label}</Label>
        </div>
        <Input
          type='text'
          inputMode='decimal'
          value={draft}
          disabled={!enabled}
          onFocus={() => {
            isFocusedRef.current = true
          }}
          onChange={(e) => {
            const raw = e.target.value
            setDraft(raw)
            const trimmed = raw.trim()
            if (
              !trimmed ||
              trimmed === '-' ||
              trimmed === '.' ||
              trimmed === '-.'
            ) {
              return
            }
            const num = Number(trimmed)
            if (Number.isFinite(num) && num >= min && num <= max) {
              onChange(num)
            }
          }}
          onBlur={() => {
            isFocusedRef.current = false
            commitDraft()
          }}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.nativeEvent.isComposing) {
              e.currentTarget.blur()
            } else if (e.key === 'Escape') {
              setDraft(String(value))
              e.currentTarget.blur()
            }
          }}
          className='h-6 w-20 text-right font-mono text-xs'
        />
      </div>
      <Slider
        value={[value]}
        min={min}
        max={max}
        step={step}
        disabled={!enabled}
        onValueChange={(v) => {
          const num = Array.isArray(v) ? v[0] : v
          if (typeof num === 'number') onChange(num)
        }}
      />
    </div>
  )
}

export function StudioSettingsSheet({
  sessionId,
  config,
  groups,
  modelMeta,
  capabilities,
  isGenerating = false,
  onUpdateConfig,
  onResetConfig,
}: StudioSettingsSheetProps) {
  const { t } = useTranslation()
  const open = usePlaygroundStore((s) => s.studioSettingsOpen)
  const targetSection = usePlaygroundStore((s) => s.studioSettingsSection)
  const setOpen = usePlaygroundStore((s) => s.setStudioSettingsOpen)
  const [modelDraft, setModelDraft] = useState(config.model)
  const [stopDraft, setStopDraft] = useState('')

  useEffect(() => {
    setModelDraft(config.model)
  }, [sessionId, config.model])

  useEffect(() => {
    setStopDraft('')
  }, [sessionId])

  const commitModelDraft = () => {
    const trimmed = modelDraft.trim()
    if (!trimmed) {
      setModelDraft(config.model)
      return
    }
    if (trimmed !== config.model) {
      onUpdateConfig({ model: trimmed })
    }
    if (trimmed !== modelDraft) {
      setModelDraft(trimmed)
    }
  }

  const generalRef = useRef<HTMLElement>(null)
  const systemRef = useRef<HTMLElement>(null)
  const imageRef = useRef<HTMLElement>(null)
  const thinkingRef = useRef<HTMLElement>(null)
  const toolsRef = useRef<HTMLElement>(null)
  const parametersRef = useRef<HTMLElement>(null)

  useEffect(() => {
    if (!open || !targetSection) return
    const refMap: Record<string, RefObject<HTMLElement | null>> = {
      general: generalRef,
      system: systemRef,
      image: imageRef,
      thinking: thinkingRef,
      tools: toolsRef,
      parameters: parametersRef,
    }
    const timer = window.setTimeout(() => {
      refMap[targetSection]?.current?.scrollIntoView({
        behavior: 'smooth',
        block: 'start',
      })
    }, 60)
    return () => window.clearTimeout(timer)
  }, [open, targetSection])

  const groupItems = useMemo(
    () =>
      groups.map((g) => ({
        value: g.value,
        label:
          typeof g.ratio === 'number' ? `${g.label} (${g.ratio}x)` : g.label,
      })),
    [groups]
  )

  const thinkingModeItems = useMemo(
    () => [
      { value: 'default', label: t('Default') },
      { value: 'off', label: t('Off') },
      { value: 'effort', label: t('Effort Level') },
      { value: 'budget', label: t('Token Budget') },
    ],
    [t]
  )

  const effortItems = useMemo(
    () => [
      { value: 'none', label: t('None') },
      { value: 'minimal', label: t('Minimal') },
      { value: 'low', label: t('Low') },
      { value: 'medium', label: t('Medium') },
      { value: 'high', label: t('High') },
      { value: 'xhigh', label: t('Extra High') },
      { value: 'max', label: t('Max') },
    ],
    [t]
  )

  const searchSizeItems = useMemo(
    () => [
      { value: 'low', label: t('Low') },
      { value: 'medium', label: t('Medium') },
      { value: 'high', label: t('High') },
    ],
    [t]
  )

  const aspectItems = useMemo(
    () => IMAGE_ASPECT_RATIOS.map((r) => ({ value: r, label: r })),
    []
  )
  const resItems = useMemo(
    () => GEMINI_IMAGE_RESOLUTIONS.map((r) => ({ value: r, label: r })),
    []
  )
  const sizeItems = useMemo(() => {
    const items: Array<{ value: string; label: string }> =
      DEDICATED_IMAGE_SIZES.map((s) => ({
        value: s,
        label: s === 'auto' ? t('Auto') : s,
      }))
    const current = config.imageConfig.size.trim()
    if (
      current &&
      !(DEDICATED_IMAGE_SIZES as readonly string[]).includes(current)
    ) {
      items.push({ value: current, label: current })
    }
    return items
  }, [config.imageConfig.size, t])
  const qualityItems = useMemo(
    () => DEDICATED_IMAGE_QUALITIES.map((q) => ({ value: q, label: q })),
    []
  )

  const toggleParam = (key: keyof ParameterEnabled, checked: boolean) => {
    onUpdateConfig((prev) => ({
      ...prev,
      parameterEnabled: {
        ...prev.parameterEnabled,
        [key]: checked,
      },
    }))
  }

  const addStopSequence = () => {
    const trimmed = stopDraft.trim()
    if (!trimmed || config.stopSequences.length >= 5) return
    if (!config.stopSequences.includes(trimmed)) {
      onUpdateConfig((prev) => ({
        ...prev,
        stopSequences: [...prev.stopSequences, trimmed],
        parameterEnabled: { ...prev.parameterEnabled, stop: true },
      }))
    }
    setStopDraft('')
  }

  const removeStopSequence = (seq: string) => {
    onUpdateConfig((prev) => ({
      ...prev,
      stopSequences: prev.stopSequences.filter((s) => s !== seq),
    }))
  }

  const effectiveMode = resolveEffectiveRequestMode(
    capabilities,
    config.requestMode
  )
  const isImageApiMode = effectiveMode === 'image'

  const requestModeItems = useMemo(
    () => [
      {
        value: 'auto',
        label:
          capabilities.defaultRequestMode === 'image'
            ? `${t('Auto')} (${t('Image')})`
            : `${t('Auto')} (${t('Chat')})`,
      },
      { value: 'chat', label: t('Chat') },
      { value: 'image', label: t('Image') },
    ],
    [capabilities.defaultRequestMode, t]
  )

  const ctxLabel = formatContextLength(capabilities.contextLength)
  const maxOutLabel = formatContextLength(capabilities.maxOutputTokens)

  return (
    <Sheet open={open} onOpenChange={setOpen}>
      <SheetContent
        side='right'
        className='flex w-full flex-col gap-0 p-0 sm:max-w-[420px]'
      >
        <SheetHeader className='border-border/60 flex-row items-center justify-between border-b px-5 py-4 pr-12'>
          <div>
            <SheetTitle className='text-base'>{t('Studio Settings')}</SheetTitle>
            <SheetDescription className='text-xs'>
              {t('Configure system instructions, tools, and model parameters.')}
            </SheetDescription>
          </div>
          <Button
            type='button'
            variant='ghost'
            size='sm'
            onClick={onResetConfig}
            className='text-muted-foreground hover:text-foreground h-7 gap-1 px-2 text-xs'
          >
            <RotateCcw className='size-3.5' />
            <span>{t('Reset')}</span>
          </Button>
        </SheetHeader>

        <ScrollArea className='min-h-0 flex-1 overflow-hidden'>
          <div className='space-y-6 p-5'>
            {/* Model summary & Group */}
            <section ref={generalRef} className='space-y-3'>
              <div className='flex flex-wrap items-center gap-1.5'>
                <Badge variant='secondary' className='font-mono text-[11px]'>
                  {config.model || t('No model')}
                </Badge>
                {config.model && !modelMeta && (
                  <Badge variant='outline' className='text-[10px]'>
                    {t('Custom')}
                  </Badge>
                )}
                {ctxLabel && (
                  <Badge variant='outline' className='text-[10px]'>
                    {t('Context')}: {ctxLabel}
                  </Badge>
                )}
                {maxOutLabel && (
                  <Badge variant='outline' className='text-[10px]'>
                    {t('Max Out')}: {maxOutLabel}
                  </Badge>
                )}
                {capabilities.supportsDualMode && (
                  <Badge variant='outline' className='text-[10px]'>
                    {t('Chat + Image')}
                  </Badge>
                )}
                {capabilities.supportsNativeImageOutput && (
                  <Badge variant='outline' className='text-[10px]'>
                    {t('Native Image')}
                  </Badge>
                )}
                {capabilities.isDedicatedImageModel && (
                  <Badge variant='outline' className='text-[10px]'>
                    {t('Image Model')}
                  </Badge>
                )}
              </div>

              {modelMeta?.description && (
                <p className='text-muted-foreground text-xs leading-relaxed'>
                  {modelMeta.description}
                </p>
              )}

              <div className='space-y-1.5'>
                <Label className='text-xs font-medium'>{t('Model')}</Label>
                <div className='flex items-center gap-1.5'>
                  <Input
                    value={modelDraft}
                    disabled={isGenerating}
                    onChange={(e) => setModelDraft(e.target.value)}
                    onBlur={commitModelDraft}
                    onKeyDown={(e) => {
                      if (
                        e.key === 'Enter' &&
                        !e.nativeEvent.isComposing &&
                        e.keyCode !== 229
                      ) {
                        e.preventDefault()
                        commitModelDraft()
                      } else if (e.key === 'Escape') {
                        setModelDraft(config.model)
                      }
                    }}
                    placeholder={t('Enter model name')}
                    className='h-8 font-mono text-xs'
                  />
                  {modelDraft.trim() !== '' &&
                    modelDraft.trim() !== config.model && (
                      <Button
                        type='button'
                        size='sm'
                        variant='secondary'
                        disabled={isGenerating}
                        onMouseDown={(e) => e.preventDefault()}
                        onClick={commitModelDraft}
                        className='h-8 shrink-0 px-2.5 text-xs'
                      >
                        {t('Confirm')}
                      </Button>
                    )}
                </div>
              </div>

              {capabilities.supportsDualMode && (
                <div className='space-y-1.5'>
                  <Label className='text-xs font-medium'>{t('API Mode')}</Label>
                  <Select
                    items={requestModeItems}
                    value={config.requestMode ?? 'auto'}
                    disabled={isGenerating}
                    onValueChange={(v) => {
                      if (v) {
                        onUpdateConfig({
                          requestMode: v as PlaygroundRequestMode,
                        })
                      }
                    }}
                  >
                    <SelectTrigger size='sm' className='w-full text-xs'>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent alignItemWithTrigger={false}>
                      <SelectGroup>
                        {requestModeItems.map((item) => (
                          <SelectItem key={item.value} value={item.value}>
                            {item.label}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </div>
              )}

              {groups.length > 0 && (
                <div className='space-y-1.5'>
                  <Label className='text-xs font-medium'>{t('Group')}</Label>
                  <Select
                    items={groupItems}
                    value={config.group}
                    onValueChange={(v) => {
                      if (v) onUpdateConfig({ group: v })
                    }}
                  >
                    <SelectTrigger size='sm' className='w-full text-xs'>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent alignItemWithTrigger={false}>
                      <SelectGroup>
                        {groupItems.map((item) => (
                          <SelectItem key={item.value} value={item.value}>
                            {item.label}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </div>
              )}
            </section>

            {/* System Instructions (chat models only) */}
            {!isImageApiMode && (
              <>
                <Separator />
                <section ref={systemRef} className='space-y-2'>
                  <div className='flex items-center justify-between'>
                    <Label className='text-xs font-semibold'>
                      {t('System Instructions')}
                    </Label>
                    {config.systemInstruction && (
                      <Button
                        type='button'
                        variant='ghost'
                        size='sm'
                        onClick={() =>
                          onUpdateConfig({ systemInstruction: '' })
                        }
                        className='text-muted-foreground h-6 px-1.5 text-[11px]'
                      >
                        {t('Clear')}
                      </Button>
                    )}
                  </div>
                  <Textarea
                    value={config.systemInstruction}
                    onChange={(e) =>
                      onUpdateConfig({ systemInstruction: e.target.value })
                    }
                    rows={4}
                    placeholder={t(
                      'Define tone, role, constraints, or output formatting rules...'
                    )}
                    className='resize-y text-xs leading-relaxed'
                  />
                </section>
              </>
            )}

            {/* Image Settings */}
            {(isImageApiMode || capabilities.supportsNativeImageOutput) && (
              <>
                <Separator />
                <section ref={imageRef} className='space-y-3'>
                  <h3 className='text-xs font-semibold'>
                    {t('Image Settings')}
                  </h3>

                  {!isImageApiMode && capabilities.supportsNativeImageOutput ? (
                    <div className='grid grid-cols-2 gap-3'>
                      <div className='space-y-1.5'>
                        <Label className='text-xs'>{t('Aspect Ratio')}</Label>
                        <Select
                          items={aspectItems}
                          value={config.imageConfig.aspectRatio}
                          onValueChange={(v) => {
                            if (v) {
                              onUpdateConfig((prev) => ({
                                ...prev,
                                imageConfig: {
                                  ...prev.imageConfig,
                                  aspectRatio: v,
                                },
                              }))
                            }
                          }}
                        >
                          <SelectTrigger size='sm' className='w-full text-xs'>
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent alignItemWithTrigger={false}>
                            <SelectGroup>
                              {aspectItems.map((item) => (
                                <SelectItem key={item.value} value={item.value}>
                                  {item.label}
                                </SelectItem>
                              ))}
                            </SelectGroup>
                          </SelectContent>
                        </Select>
                      </div>

                      <div className='space-y-1.5'>
                        <Label className='text-xs'>{t('Resolution')}</Label>
                        <Select
                          items={resItems}
                          value={config.imageConfig.imageSize}
                          onValueChange={(v) => {
                            if (v) {
                              onUpdateConfig((prev) => ({
                                ...prev,
                                imageConfig: {
                                  ...prev.imageConfig,
                                  imageSize: v as '1K' | '2K' | '4K',
                                },
                              }))
                            }
                          }}
                        >
                          <SelectTrigger size='sm' className='w-full text-xs'>
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent alignItemWithTrigger={false}>
                            <SelectGroup>
                              {resItems.map((item) => (
                                <SelectItem key={item.value} value={item.value}>
                                  {item.label}
                                </SelectItem>
                              ))}
                            </SelectGroup>
                          </SelectContent>
                        </Select>
                      </div>
                    </div>
                  ) : (
                    <div className='space-y-3'>
                      <div className='grid grid-cols-2 gap-3'>
                        <div className='space-y-1.5'>
                          <Label className='text-xs'>{t('Size')}</Label>
                          <Select
                            items={sizeItems}
                            value={config.imageConfig.size.trim() || 'auto'}
                            onValueChange={(v) => {
                              if (v) {
                                onUpdateConfig((prev) => ({
                                  ...prev,
                                  imageConfig: {
                                    ...prev.imageConfig,
                                    size: v,
                                  },
                                }))
                              }
                            }}
                          >
                            <SelectTrigger size='sm' className='w-full text-xs'>
                              <SelectValue />
                            </SelectTrigger>
                            <SelectContent alignItemWithTrigger={false}>
                              <SelectGroup>
                                {sizeItems.map((item) => (
                                  <SelectItem
                                    key={item.value}
                                    value={item.value}
                                  >
                                    {item.label}
                                  </SelectItem>
                                ))}
                              </SelectGroup>
                            </SelectContent>
                          </Select>
                        </div>

                        <div className='space-y-1.5'>
                          <Label className='text-xs'>{t('Quality')}</Label>
                          <Select
                            items={qualityItems}
                            value={config.imageConfig.quality}
                            onValueChange={(v) => {
                              if (v) {
                                onUpdateConfig((prev) => ({
                                  ...prev,
                                  imageConfig: {
                                    ...prev.imageConfig,
                                    quality:
                                      v as SessionConfig['imageConfig']['quality'],
                                  },
                                }))
                              }
                            }}
                          >
                            <SelectTrigger size='sm' className='w-full text-xs'>
                              <SelectValue />
                            </SelectTrigger>
                            <SelectContent alignItemWithTrigger={false}>
                              <SelectGroup>
                                {qualityItems.map((item) => (
                                  <SelectItem
                                    key={item.value}
                                    value={item.value}
                                  >
                                    {item.label}
                                  </SelectItem>
                                ))}
                              </SelectGroup>
                            </SelectContent>
                          </Select>
                        </div>
                      </div>

                      <div className='space-y-1.5'>
                        <Label className='text-xs'>{t('Custom Size')}</Label>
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
                          className='h-8 font-mono text-xs'
                        />
                      </div>

                      <div className='space-y-1.5'>
                        <div className='flex items-center justify-between text-xs'>
                          <Label className='text-xs'>{t('Image Count')}</Label>
                          <span className='font-mono'>
                            {config.imageConfig.n}
                          </span>
                        </div>
                        <Slider
                          value={[config.imageConfig.n]}
                          min={1}
                          max={4}
                          step={1}
                          onValueChange={(v) => {
                            const num = Array.isArray(v) ? v[0] : v
                            if (typeof num === 'number') {
                              onUpdateConfig((prev) => ({
                                ...prev,
                                imageConfig: { ...prev.imageConfig, n: num },
                              }))
                            }
                          }}
                        />
                      </div>

                      <div className='flex items-start justify-between gap-3 pt-1'>
                        <div className='space-y-0.5'>
                          <Label className='text-xs'>{t('Stream')}</Label>
                          <p className='text-muted-foreground text-[11px] leading-snug'>
                            {t(
                              'Enable SSE streaming for image models that support it (off by default).'
                            )}
                          </p>
                        </div>
                        <Switch
                          size='sm'
                          checked={config.imageConfig.stream}
                          onCheckedChange={(checked) =>
                            onUpdateConfig((prev) => ({
                              ...prev,
                              imageConfig: {
                                ...prev.imageConfig,
                                stream: checked,
                              },
                            }))
                          }
                        />
                      </div>
                    </div>
                  )}
                </section>
              </>
            )}

            {/* Thinking Controls */}
            {!isImageApiMode && (
              <>
                <Separator />
                <section ref={thinkingRef} className='space-y-3'>
                  <div className='flex items-center justify-between gap-2'>
                    <div>
                      <h3 className='text-xs font-semibold'>{t('Thinking')}</h3>
                      <p className='text-muted-foreground text-[11px]'>
                        {t('Control reasoning depth and thought visibility.')}
                      </p>
                    </div>
                    <Select
                      items={thinkingModeItems}
                      value={config.thinking.mode}
                      onValueChange={(v) => {
                        if (v) {
                          onUpdateConfig((prev) => ({
                            ...prev,
                            thinking: {
                              ...prev.thinking,
                              mode: v as ThinkingMode,
                            },
                          }))
                        }
                      }}
                    >
                      <SelectTrigger size='sm' className='w-32 text-xs'>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent alignItemWithTrigger={false}>
                        <SelectGroup>
                          {thinkingModeItems.map((item) => (
                            <SelectItem key={item.value} value={item.value}>
                              {item.label}
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </div>

                  {config.thinking.mode === 'effort' && (
                    <div className='flex items-center justify-between gap-2'>
                      <Label className='text-xs'>{t('Effort Level')}</Label>
                      <Select
                        items={effortItems}
                        value={config.thinking.effort}
                        onValueChange={(v) => {
                          if (v) {
                            onUpdateConfig((prev) => ({
                              ...prev,
                              thinking: {
                                ...prev.thinking,
                                effort: v as ThinkingEffort,
                              },
                            }))
                          }
                        }}
                      >
                        <SelectTrigger size='sm' className='w-36 text-xs'>
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent alignItemWithTrigger={false}>
                          <SelectGroup>
                            {effortItems.map((item) => (
                              <SelectItem key={item.value} value={item.value}>
                                {item.label}
                              </SelectItem>
                            ))}
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                    </div>
                  )}

                  {config.thinking.mode === 'budget' && (
                    <div className='space-y-1.5'>
                      <div className='flex items-center justify-between text-xs'>
                        <Label className='text-xs'>
                          {t('Thinking Budget')}
                        </Label>
                        <span className='font-mono'>
                          {config.thinking.budget.toLocaleString()}
                        </span>
                      </div>
                      <Slider
                        value={[config.thinking.budget]}
                        min={0}
                        max={32768}
                        step={512}
                        onValueChange={(v) => {
                          const num = Array.isArray(v) ? v[0] : v
                          if (typeof num === 'number') {
                            onUpdateConfig((prev) => ({
                              ...prev,
                              thinking: { ...prev.thinking, budget: num },
                            }))
                          }
                        }}
                      />
                    </div>
                  )}

                  {capabilities.providerFamily === 'gemini' &&
                    config.thinking.mode !== 'off' &&
                    config.thinking.mode !== 'default' && (
                      <div className='flex items-center justify-between'>
                        <Label className='text-xs'>
                          {t('Include Thoughts')}
                        </Label>
                        <Switch
                          size='sm'
                          checked={config.thinking.includeThoughts}
                          onCheckedChange={(checked) =>
                            onUpdateConfig((prev) => ({
                              ...prev,
                              thinking: {
                                ...prev.thinking,
                                includeThoughts: checked,
                              },
                            }))
                          }
                        />
                      </div>
                    )}
                </section>
              </>
            )}

            {/* Tools (chat models only) */}
            {!isImageApiMode && (
              <>
                <Separator />
                <section ref={toolsRef} className='space-y-4'>
                  <h3 className='text-xs font-semibold'>{t('Tools')}</h3>

                  {/* Web / Google Search */}
                  <div className='space-y-2'>
                    <div className='flex items-center justify-between gap-2'>
                      <div>
                        <Label className='text-xs font-medium'>
                          {capabilities.supportsGoogleTools
                            ? t('Grounding with Google Search')
                            : t('Web Search')}
                        </Label>
                        <p className='text-muted-foreground text-[11px]'>
                          {t('Retrieve live web results with citations.')}
                        </p>
                      </div>
                      <Switch
                        size='sm'
                        checked={config.tools.webSearch}
                        onCheckedChange={(checked) =>
                          onUpdateConfig((prev) => ({
                            ...prev,
                            tools: { ...prev.tools, webSearch: checked },
                          }))
                        }
                      />
                    </div>

                    {config.tools.webSearch && (
                        <div className='flex items-center justify-between gap-2 pl-2'>
                          <Label className='text-muted-foreground text-[11px]'>
                            {t('Search Context Size')}
                          </Label>
                          <Select
                            items={searchSizeItems}
                            value={config.tools.searchContextSize}
                            onValueChange={(v) => {
                              if (v) {
                                onUpdateConfig((prev) => ({
                                  ...prev,
                                  tools: {
                                    ...prev.tools,
                                    searchContextSize: v as
                                      | 'low'
                                      | 'medium'
                                      | 'high',
                                  },
                                }))
                              }
                            }}
                          >
                            <SelectTrigger size='sm' className='w-28 text-xs'>
                              <SelectValue />
                            </SelectTrigger>
                            <SelectContent alignItemWithTrigger={false}>
                              <SelectGroup>
                                {searchSizeItems.map((item) => (
                                  <SelectItem
                                    key={item.value}
                                    value={item.value}
                                  >
                                    {item.label}
                                  </SelectItem>
                                ))}
                              </SelectGroup>
                            </SelectContent>
                          </Select>
                        </div>
                      )}
                  </div>

                  {/* Gemini-native Code Execution & URL Context */}
                  {capabilities.supportsGoogleTools && (
                    <>
                      <div className='flex items-center justify-between gap-2'>
                        <div>
                          <Label className='text-xs font-medium'>
                            {t('Code Execution')}
                          </Label>
                          <p className='text-muted-foreground text-[11px]'>
                            {t('Let Gemini write and execute Python code.')}
                          </p>
                        </div>
                        <Switch
                          size='sm'
                          checked={config.tools.codeExecution}
                          onCheckedChange={(checked) =>
                            onUpdateConfig((prev) => ({
                              ...prev,
                              tools: { ...prev.tools, codeExecution: checked },
                            }))
                          }
                        />
                      </div>

                      <div className='flex items-center justify-between gap-2'>
                        <div>
                          <Label className='text-xs font-medium'>
                            {t('URL Context')}
                          </Label>
                          <p className='text-muted-foreground text-[11px]'>
                            {t(
                              'Allow Gemini to fetch and inspect URLs mentioned in prompts.'
                            )}
                          </p>
                        </div>
                        <Switch
                          size='sm'
                          checked={config.tools.urlContext}
                          onCheckedChange={(checked) =>
                            onUpdateConfig((prev) => ({
                              ...prev,
                              tools: { ...prev.tools, urlContext: checked },
                            }))
                          }
                        />
                      </div>
                    </>
                  )}

                  <StructuredOutputEditor
                    value={config.structuredOutput}
                    onChange={(next) =>
                      onUpdateConfig({ structuredOutput: next })
                    }
                  />

                  <FunctionDeclarationsEditor
                    functions={config.tools.functions}
                    toolChoice={config.tools.toolChoice}
                    onChangeFunctions={(next) =>
                      onUpdateConfig((prev) => ({
                        ...prev,
                        tools: { ...prev.tools, functions: next },
                      }))
                    }
                    onChangeToolChoice={(next) =>
                      onUpdateConfig((prev) => ({
                        ...prev,
                        tools: { ...prev.tools, toolChoice: next },
                      }))
                    }
                  />
                </section>
              </>
            )}

            {/* Generation Parameters (chat models only) */}
            {!isImageApiMode && (
              <>
                <Separator />
                <section ref={parametersRef} className='space-y-4'>
                  <div className='flex items-center justify-between'>
                    <h3 className='text-xs font-semibold'>
                      {t('Generation Parameters')}
                    </h3>
                    <div className='flex items-center gap-2'>
                      <Label className='text-xs'>{t('Stream')}</Label>
                      <Switch
                        size='sm'
                        checked={config.stream}
                        onCheckedChange={(checked) =>
                          onUpdateConfig({ stream: checked })
                        }
                      />
                    </div>
                  </div>

                  <ParamSliderRow
                    label='Temperature'
                    enabled={config.parameterEnabled.temperature}
                    onToggle={(c) => toggleParam('temperature', c)}
                    value={config.temperature}
                    min={0}
                    max={2}
                    step={0.05}
                    onChange={(v) => onUpdateConfig({ temperature: v })}
                  />

                  <ParamSliderRow
                    label='Top P'
                    enabled={config.parameterEnabled.top_p}
                    onToggle={(c) => toggleParam('top_p', c)}
                    value={config.top_p}
                    min={0}
                    max={1}
                    step={0.05}
                    onChange={(v) => onUpdateConfig({ top_p: v })}
                  />

                  <ParamSliderRow
                    label='Top K'
                    enabled={config.parameterEnabled.top_k}
                    onToggle={(c) => toggleParam('top_k', c)}
                    value={config.top_k}
                    min={1}
                    max={100}
                    step={1}
                    onChange={(v) => onUpdateConfig({ top_k: v })}
                  />

                  <ParamSliderRow
                    label={t('Max Output Tokens')}
                    enabled={config.parameterEnabled.max_tokens}
                    onToggle={(c) => toggleParam('max_tokens', c)}
                    value={config.max_tokens}
                    min={64}
                    max={Math.max(65536, capabilities.maxOutputTokens ?? 65536)}
                    step={64}
                    onChange={(v) => onUpdateConfig({ max_tokens: v })}
                  />

                  <ParamSliderRow
                    label='Frequency Penalty'
                    enabled={config.parameterEnabled.frequency_penalty}
                    onToggle={(c) => toggleParam('frequency_penalty', c)}
                    value={config.frequency_penalty}
                    min={-2}
                    max={2}
                    step={0.1}
                    onChange={(v) => onUpdateConfig({ frequency_penalty: v })}
                  />

                  <ParamSliderRow
                    label='Presence Penalty'
                    enabled={config.parameterEnabled.presence_penalty}
                    onToggle={(c) => toggleParam('presence_penalty', c)}
                    value={config.presence_penalty}
                    min={-2}
                    max={2}
                    step={0.1}
                    onChange={(v) => onUpdateConfig({ presence_penalty: v })}
                  />

                  {/* Seed */}
                  <div className='flex items-center justify-between gap-2'>
                    <div className='flex items-center gap-2'>
                      <Switch
                        size='sm'
                        checked={config.parameterEnabled.seed}
                        onCheckedChange={(c) => toggleParam('seed', c)}
                      />
                      <Label className='text-xs font-medium'>Seed</Label>
                    </div>
                    <Input
                      type='number'
                      value={config.seed ?? ''}
                      disabled={!config.parameterEnabled.seed}
                      placeholder={t('Random')}
                      onChange={(e) => {
                        const raw = e.target.value
                        onUpdateConfig({
                          seed: raw === '' ? null : Number(raw),
                        })
                      }}
                      className='h-7 w-28 text-right font-mono text-xs'
                    />
                  </div>

                  {/* Stop Sequences */}
                  <div className='space-y-2'>
                    <div className='flex items-center gap-2'>
                      <Switch
                        size='sm'
                        checked={config.parameterEnabled.stop}
                        onCheckedChange={(c) => toggleParam('stop', c)}
                      />
                      <Label className='text-xs font-medium'>
                        {t('Stop Sequences')}
                      </Label>
                    </div>
                    <div className='flex gap-1.5'>
                      <Input
                        value={stopDraft}
                        onChange={(e) => setStopDraft(e.target.value)}
                        onKeyDown={(e) => {
                          if (
                            e.key === 'Enter' &&
                            !e.nativeEvent.isComposing &&
                            e.keyCode !== 229
                          ) {
                            e.preventDefault()
                            addStopSequence()
                          }
                        }}
                        disabled={config.stopSequences.length >= 5}
                        placeholder={t('Press Enter to add (max 5)')}
                        className='h-7 flex-1 text-xs'
                      />
                      <Button
                        type='button'
                        variant='outline'
                        size='sm'
                        disabled={
                          !stopDraft.trim() || config.stopSequences.length >= 5
                        }
                        onClick={addStopSequence}
                        className='h-7 text-xs'
                      >
                        {t('Add')}
                      </Button>
                    </div>
                    {config.stopSequences.length > 0 && (
                      <div className='flex flex-wrap gap-1.5'>
                        {config.stopSequences.map((seq) => (
                          <Badge
                            key={seq}
                            variant='secondary'
                            className='gap-1 pr-1 font-mono text-[11px]'
                          >
                            <span>{seq}</span>
                            <button
                              type='button'
                              onClick={() => removeStopSequence(seq)}
                              className='hover:text-destructive rounded-full p-0.5'
                            >
                              <X className='size-3' />
                            </button>
                          </Badge>
                        ))}
                      </div>
                    )}
                  </div>
                </section>
              </>
            )}
          </div>
        </ScrollArea>
      </SheetContent>
    </Sheet>
  )
}
