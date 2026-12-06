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
import {
  Brain,
  Code2,
  Globe,
  ImageIcon,
  PenLine,
  Sparkles,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { useAuthStore } from '@/stores/auth-store'
import type { ModelCapabilities } from '../types'

interface PlaygroundWelcomeProps {
  capabilities: ModelCapabilities
  requestMode: 'chat' | 'image'
  onSelectPrompt: (prompt: string) => void
  onSelectCreateImage: () => void
  onSelectWebResearch: (prompt: string) => void
  onSelectDeepThink: (prompt: string) => void
}

export function PlaygroundWelcome({
  capabilities,
  requestMode,
  onSelectPrompt,
  onSelectCreateImage,
  onSelectWebResearch,
  onSelectDeepThink,
}: PlaygroundWelcomeProps) {
  const { t } = useTranslation()
  const user = useAuthStore((s) => s.auth.user)
  const displayName = user?.display_name || user?.username || ''
  const isImageApiMode =
    requestMode === 'image' || capabilities.isDedicatedImageModel

  const quickActions = isImageApiMode
    ? [
        {
          id: 'image',
          icon: ImageIcon,
          label: t('Create image'),
          accent: 'text-emerald-500',
          onClick: onSelectCreateImage,
        },
      ]
    : [
        {
          id: 'image',
          icon: ImageIcon,
          label: t('Create image'),
          accent: 'text-emerald-500',
          onClick: onSelectCreateImage,
        },
        {
          id: 'write',
          icon: PenLine,
          label: t('Write anything'),
          accent: 'text-blue-500',
          onClick: () =>
            onSelectPrompt(
              t(
                'Help me draft a concise, well-structured product launch announcement.'
              )
            ),
        },
        {
          id: 'code',
          icon: Code2,
          label: t('Help me code'),
          accent: 'text-violet-500',
          onClick: () =>
            onSelectPrompt(
              t(
                'Write a clean TypeScript debounce utility with cancel support and explain edge cases.'
              )
            ),
        },
        {
          id: 'research',
          icon: Globe,
          label: t('Web research'),
          accent: 'text-sky-500',
          onClick: () =>
            onSelectWebResearch(
              t('Summarize the latest developments in multimodal AI models.')
            ),
        },
        {
          id: 'think',
          icon: Brain,
          label: t('Deep reasoning'),
          accent: 'text-amber-500',
          onClick: () =>
            onSelectDeepThink(
              t(
                'Compare the tradeoffs between SQLite, PostgreSQL, and IndexedDB for local-first apps.'
              )
            ),
        },
      ]

  return (
    <div className='mx-auto flex h-full w-full max-w-3xl flex-col items-center justify-center px-4 py-10'>
      <div className='mb-8 flex flex-col items-center text-center'>
        <div className='bg-primary/10 text-primary mb-4 flex size-11 items-center justify-center rounded-2xl'>
          <Sparkles className='size-5' />
        </div>
        <h1 className='text-foreground text-2xl font-semibold tracking-tight sm:text-3xl'>
          {displayName
            ? t('Hello, {{name}}', { name: displayName })
            : t('Hello!')}
        </h1>
        <p className='text-muted-foreground mt-2 max-w-md text-sm sm:text-base'>
          {isImageApiMode
            ? t('Describe the image you want to create or attach one to edit.')
            : t('Where should we start today?')}
        </p>
      </div>

      <div className='flex flex-wrap items-center justify-center gap-2'>
        {quickActions.map((action) => {
          const Icon = action.icon
          return (
            <button
              key={action.id}
              type='button'
              onClick={action.onClick}
              className='border-border/70 bg-card hover:bg-accent/70 hover:border-border flex items-center gap-2 rounded-full border px-4 py-2 text-xs font-medium transition-colors sm:text-sm'
            >
              <Icon className={`size-4 ${action.accent}`} />
              <span>{action.label}</span>
            </button>
          )
        })}
      </div>
    </div>
  )
}
