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
import { useState } from 'react'
import { Loader2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import {
  Conversation,
  ConversationContent,
  ConversationScrollButton,
} from '@/components/ai-elements/conversation'
import type {
  ModelCapabilities,
  PlaygroundMessage,
  PlaygroundModelMeta,
} from '../types'
import { ImageLightbox, type LightboxImage } from './image-lightbox'
import { MessageItem } from './message-item'
import { PlaygroundWelcome } from './playground-welcome'

interface PlaygroundChatProps {
  messages: PlaygroundMessage[]
  modelMetaMap: Map<string, PlaygroundModelMeta>
  declaredToolNames: string[]
  capabilities: ModelCapabilities
  requestMode: 'chat' | 'image'
  isGenerating: boolean
  isLoadingSession?: boolean
  onRegenerate: (messageId: string) => void
  onSaveEdit: (messageId: string, content: string, resubmit: boolean) => void
  onDelete: (messageId: string) => void
  onSelectVersion: (messageId: string, versionIndex: number) => void
  onRemixImage: (url: string) => void
  onSubmitToolResult: (
    messageId: string,
    versionId: string,
    toolCallId: string,
    result: string
  ) => void
  onDismissToolCall: (
    messageId: string,
    versionId: string,
    toolCallId: string
  ) => void
  onContinueToolCalls: (messageId: string) => void
  onQuickPrompt: (prompt: string) => void
  onQuickCreateImage: () => void
  onQuickWebResearch: (prompt: string) => void
  onQuickDeepThink: (prompt: string) => void
}

export function PlaygroundChat({
  messages,
  modelMetaMap,
  declaredToolNames,
  capabilities,
  requestMode,
  isGenerating,
  isLoadingSession = false,
  onRegenerate,
  onSaveEdit,
  onDelete,
  onSelectVersion,
  onRemixImage,
  onSubmitToolResult,
  onDismissToolCall,
  onContinueToolCalls,
  onQuickPrompt,
  onQuickCreateImage,
  onQuickWebResearch,
  onQuickDeepThink,
}: PlaygroundChatProps) {
  const { t } = useTranslation()
  const [lightboxImage, setLightboxImage] = useState<LightboxImage | null>(null)

  return (
    <>
      {isLoadingSession && messages.length === 0 ? (
        <div className='text-muted-foreground flex min-h-0 flex-1 items-center justify-center gap-2 text-sm'>
          <Loader2 className='size-4 animate-spin' />
          <span>{t('Loading conversation...')}</span>
        </div>
      ) : messages.length === 0 ? (
        <div className='min-h-0 flex-1 overflow-y-auto'>
          <PlaygroundWelcome
            capabilities={capabilities}
            requestMode={requestMode}
            onSelectPrompt={onQuickPrompt}
            onSelectCreateImage={onQuickCreateImage}
            onSelectWebResearch={onQuickWebResearch}
            onSelectDeepThink={onQuickDeepThink}
          />
        </div>
      ) : (
        <Conversation className='min-h-0 flex-1'>
          <ConversationContent className='mx-auto w-full max-w-3xl space-y-6 px-4 pt-6 pb-8 sm:px-6'>
            {messages.map((message, idx) => (
              <MessageItem
                key={message.id}
                message={message}
                modelMetaMap={modelMetaMap}
                declaredToolNames={declaredToolNames}
                isGenerating={isGenerating}
                isLastMessage={idx === messages.length - 1}
                onRegenerate={onRegenerate}
                onSaveEdit={onSaveEdit}
                onDelete={onDelete}
                onSelectVersion={onSelectVersion}
                onPreviewImage={setLightboxImage}
                onRemixImage={onRemixImage}
                onSubmitToolResult={onSubmitToolResult}
                onDismissToolCall={onDismissToolCall}
                onContinueToolCalls={onContinueToolCalls}
              />
            ))}
          </ConversationContent>
          <ConversationScrollButton className='rounded-full shadow-sm' />
        </Conversation>
      )}

      <ImageLightbox
        image={lightboxImage}
        onClose={() => setLightboxImage(null)}
        onRemix={onRemixImage}
      />
    </>
  )
}
