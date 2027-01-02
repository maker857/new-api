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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { RefreshCw } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopyButton } from '@/components/copy-button'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Textarea } from '@/components/ui/textarea'
import {
  getHomepageDownloadSyncStatus,
  triggerHomepageDownloadSync,
} from '@/features/home/api'
import {
  HOMEPAGE_DOWNLOAD_PROVIDERS,
  parseHomePageStyle,
  safeHomepageActionTarget,
  safeHomePageUrl,
  type HomepageDownloadProvider,
  type HomePageStyleConfig,
} from '@/features/home/style-config'
import { toIntlLocale } from '@/i18n/languages'
import { handleServerError } from '@/lib/handle-server-error'

import { FormNavigationGuard } from '../components/form-navigation-guard'
import {
  SettingsForm,
  SettingsFormGrid,
  SettingsFormGridItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useUpdateOption } from '../hooks/use-update-option'

const TOOL_LABELS: Record<HomepageDownloadProvider, string> = {
  ponyofish: 'BrandHelper (Ponyofish)',
  claude: 'Claude Desktop',
  codex: 'Codex',
  antigravity: 'Antigravity',
}

export function HomePageStyleSection(props: { defaultValue: string }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()
  const updateOption = useUpdateOption()
  const savedConfig = parseHomePageStyle(props.defaultValue)
  const [pendingSubmitValues, setPendingSubmitValues] =
    useState<HomePageStyleConfig | null>(null)
  const form = useForm<HomePageStyleConfig>({
    defaultValues: savedConfig,
  })
  const style = useWatch({ control: form.control, name: 'style' })
  useEffect(() => {
    form.reset(parseHomePageStyle(props.defaultValue))
  }, [props.defaultValue, form])

  const syncStatusQuery = useQuery({
    queryKey: ['homepage-download-sync-status'],
    queryFn: getHomepageDownloadSyncStatus,
    enabled: savedConfig.style === 'simple',
    refetchInterval: (query) => {
      const tools = query.state.data?.tools ?? []
      return tools.some((tool) => tool.syncing) ? 5000 : false
    },
  })

  const syncMutation = useMutation({
    mutationFn: (provider?: string) => triggerHomepageDownloadSync(provider),
    onSuccess: (data) => {
      queryClient.setQueryData(['homepage-download-sync-status'], data)
      toast.success(t('Version check started'))
    },
    onError: (error) => {
      handleServerError(error, t('Failed to start version check'))
    },
  })

  const fields: {
    name: Exclude<
      keyof HomePageStyleConfig,
      'style' | 'downloadMode' | 'downloadSyncMinutes'
    >
    label: string
    multiline?: boolean
    url?: boolean
  }[] = [
    { name: 'title', label: t('Homepage title') },
    { name: 'highlight', label: t('Homepage highlighted text') },
    { name: 'description', label: t('Homepage description'), multiline: true },
    { name: 'tutorialUrl', label: t('Getting started guide URL'), url: true },
    { name: 'downloadUrl', label: t('Software download URL'), url: true },
    { name: 'apiBase', label: t('Public API base URL'), url: true },
  ]
  const cardGroups = [
    [
      { name: 'card1Title', label: t('First card title') },
      {
        name: 'card1Text',
        label: t('First card description'),
        multiline: true,
      },
    ],
    [
      { name: 'card2Title', label: t('Second card title') },
      {
        name: 'card2Text',
        label: t('Second card description'),
        multiline: true,
      },
    ],
    [
      { name: 'card3Title', label: t('Third card title') },
      {
        name: 'card3Text',
        label: t('Third card description'),
        multiline: true,
      },
    ],
  ] as const
  const renderField = ({
    name,
    label,
    multiline,
    url,
  }: (typeof fields)[number]) => (
    <FormField
      key={name}
      control={form.control}
      name={name}
      rules={
        url
          ? {
              validate: (value) =>
                !value ||
                !!(name === 'tutorialUrl' || name === 'downloadUrl'
                  ? safeHomepageActionTarget(value)
                  : safeHomePageUrl(value)) ||
                t('Enter a valid HTTP or HTTPS URL'),
            }
          : undefined
      }
      render={({ field }) => (
        <FormItem>
          <FormLabel>{label}</FormLabel>
          <FormControl>
            {multiline ? <Textarea {...field} /> : <Input {...field} />}
          </FormControl>
          <FormMessage />
        </FormItem>
      )}
    />
  )

  const commitSave = async (values: HomePageStyleConfig) => {
    const normalized = parseHomePageStyle(JSON.stringify(values))
    await updateOption.mutateAsync({
      key: 'HomePageStyleConfig',
      value: JSON.stringify(normalized),
    })
    form.reset(normalized)
    await queryClient.invalidateQueries({
      queryKey: ['homepage-download-sync-status'],
    })
  }

  const onSubmit = form.handleSubmit(async (values) => {
    const enablingSimple =
      savedConfig.style !== 'simple' && values.style === 'simple'
    const enablingProxyPrefetch =
      values.style === 'simple' &&
      values.downloadMode === 'proxy' &&
      (savedConfig.style !== 'simple' || savedConfig.downloadMode !== 'proxy')
    if (enablingSimple || enablingProxyPrefetch) {
      setPendingSubmitValues(values)
      return
    }
    await commitSave(values)
  })

  const formatTimestamp = (iso?: string) => {
    if (!iso) return t('Never')
    const date = new Date(iso)
    if (Number.isNaN(date.getTime())) return t('Never')
    return date.toLocaleString(locale)
  }

  const statusByProvider = new Map(
    (syncStatusQuery.data?.tools ?? []).map((tool) => [tool.provider, tool])
  )
  const origin =
    typeof window !== 'undefined' ? window.location.origin : ''

  return (
    <SettingsSection title={t('Homepage style')}>
      <FormNavigationGuard when={form.formState.isDirty} />
      <ConfirmDialog
        open={pendingSubmitValues !== null}
        onOpenChange={(open) => {
          if (!open) setPendingSubmitValues(null)
        }}
        title={t('Enable simple homepage style?')}
        desc={t(
          'Switching to the simple homepage enables client download routes and automatic background pre-downloading of installer packages when proxy mode is active, which may use significant server disk space.'
        )}
        confirmText={t('Confirm switch')}
        isLoading={updateOption.isPending}
        handleConfirm={async () => {
          if (!pendingSubmitValues) return
          const values = pendingSubmitValues
          setPendingSubmitValues(null)
          await commitSave(values)
        }}
      />
      <Form {...form}>
        <SettingsForm onSubmit={onSubmit}>
          <SettingsPageFormActions
            onSave={onSubmit}
            isSaving={updateOption.isPending}
            onReset={() => form.reset()}
            isResetDisabled={!form.formState.isDirty}
          />
          <FormField
            control={form.control}
            name='style'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Homepage style')}</FormLabel>
                <Select
                  items={[
                    { value: 'default', label: t('Default') },
                    { value: 'simple', label: t('Simple') },
                  ]}
                  value={field.value}
                  onValueChange={field.onChange}
                >
                  <FormControl>
                    <SelectTrigger className='w-full sm:w-64'>
                      <SelectValue />
                    </SelectTrigger>
                  </FormControl>
                  <SelectContent alignItemWithTrigger={false}>
                    <SelectItem value='default'>{t('Default')}</SelectItem>
                    <SelectItem value='simple'>{t('Simple')}</SelectItem>
                  </SelectContent>
                </Select>
                <FormMessage />
              </FormItem>
            )}
          />
          {style === 'simple' && (
            <>
              <FormField
                control={form.control}
                name='downloadMode'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{t('Download mode')}</FormLabel>
                    <Select
                      items={[
                        {
                          value: 'proxy',
                          label: t('Download through this server'),
                        },
                        {
                          value: 'direct',
                          label: t('Open publisher links directly'),
                        },
                      ]}
                      value={field.value}
                      onValueChange={field.onChange}
                    >
                      <FormControl>
                        <SelectTrigger className='w-full sm:w-80'>
                          <SelectValue />
                        </SelectTrigger>
                      </FormControl>
                      <SelectContent alignItemWithTrigger={false}>
                        <SelectItem value='proxy'>
                          {t('Download through this server')}
                        </SelectItem>
                        <SelectItem value='direct'>
                          {t('Open publisher links directly')}
                        </SelectItem>
                      </SelectContent>
                    </Select>
                    <p className='text-muted-foreground text-xs'>
                      {t(
                        'Proxy mode streams installer files through this server; direct mode sends users to the publisher.'
                      )}
                    </p>
                    <FormMessage />
                  </FormItem>
                )}
              />
              <p className='text-muted-foreground text-sm'>
                {t(
                  'Leave guide and download links blank to use the built-in pages. Leave card fields blank to hide the card.'
                )}
              </p>
              <SettingsFormGrid>
                {fields.map(renderField)}
                {cardGroups.map((group) => (
                  <SettingsFormGridItem
                    key={group[0].name}
                    className='space-y-6'
                  >
                    {group.map(renderField)}
                  </SettingsFormGridItem>
                ))}
              </SettingsFormGrid>
              <div className='space-y-4 rounded-xl border p-4'>
                <div className='flex flex-wrap items-center justify-between gap-2'>
                  <div>
                    <h3 className='text-sm font-medium'>
                      {t('Download version check & sync')}
                    </h3>
                    <p className='text-muted-foreground text-xs'>
                      {t(
                        'Configure how often each tool checks for new releases (in minutes). Minimum 5 minutes; enter 0 to disable automatic checks.'
                      )}
                    </p>
                  </div>
                  {savedConfig.style === 'simple' && (
                    <Button
                      type='button'
                      size='sm'
                      variant='outline'
                      disabled={syncMutation.isPending}
                      onClick={() => syncMutation.mutate(undefined)}
                    >
                      <RefreshCw
                        aria-hidden='true'
                        className={
                          syncMutation.isPending ? 'animate-spin' : undefined
                        }
                      />
                      {t('Check all now')}
                    </Button>
                  )}
                </div>
                <div className='grid gap-4 md:grid-cols-2'>
                  {HOMEPAGE_DOWNLOAD_PROVIDERS.map((provider) => {
                    const toolStatus = statusByProvider.get(provider)
                    return (
                      <div
                        key={provider}
                        className='space-y-3 rounded-lg border p-3'
                      >
                        <div className='flex flex-wrap items-center justify-between gap-2'>
                          <div className='flex items-center gap-2'>
                            <span className='text-sm font-medium'>
                              {TOOL_LABELS[provider]}
                            </span>
                            {toolStatus?.version && (
                              <Badge variant='secondary'>
                                v{toolStatus.version}
                              </Badge>
                            )}
                            {toolStatus?.syncing && (
                              <Badge variant='outline'>
                                {t('Syncing...')}
                              </Badge>
                            )}
                          </div>
                          {savedConfig.style === 'simple' && (
                            <Button
                              type='button'
                              size='sm'
                              variant='ghost'
                              disabled={
                                syncMutation.isPending || toolStatus?.syncing
                              }
                              onClick={() => syncMutation.mutate(provider)}
                            >
                              <RefreshCw
                                aria-hidden='true'
                                className={
                                  toolStatus?.syncing
                                    ? 'animate-spin'
                                    : undefined
                                }
                              />
                              {t('Check now')}
                            </Button>
                          )}
                        </div>
                        <FormField
                          control={form.control}
                          name={`downloadSyncMinutes.${provider}`}
                          rules={{
                            validate: (value) => {
                              const num = Number(value)
                              if (!Number.isFinite(num) || num < 0) {
                                return t('Enter 0 or a value of at least 5')
                              }
                              if (num > 0 && num < 5) {
                                return t('Enter 0 or a value of at least 5')
                              }
                              return true
                            },
                          }}
                          render={({ field }) => (
                            <FormItem>
                              <FormLabel>
                                {t('Check interval (minutes)')}
                              </FormLabel>
                              <FormControl>
                                <Input
                                  type='number'
                                  min={0}
                                  max={10080}
                                  step={1}
                                  value={
                                    Number.isNaN(field.value)
                                      ? ''
                                      : field.value
                                  }
                                  onChange={(e) => {
                                    const raw = e.target.value
                                    field.onChange(
                                      raw === '' ? Number.NaN : Number(raw)
                                    )
                                  }}
                                  onBlur={(e) => {
                                    if (e.target.value === '') {
                                      field.onChange(0)
                                    }
                                    field.onBlur()
                                  }}
                                />
                              </FormControl>
                              <FormMessage />
                            </FormItem>
                          )}
                        />
                        {toolStatus && (
                          <div className='text-muted-foreground space-y-1.5 text-xs'>
                            <div className='flex flex-wrap gap-x-4 gap-y-1'>
                              <span>
                                {t('Cached files')}: {toolStatus.cached_files}/
                                {toolStatus.total_files}
                              </span>
                              <span>
                                {t('Last synced')}:{' '}
                                {formatTimestamp(toolStatus.last_synced_at)}
                              </span>
                            </div>
                            {toolStatus.last_error && (
                              <p className='text-destructive break-all'>
                                {toolStatus.last_error}
                              </p>
                            )}
                            {toolStatus.download_urls &&
                              toolStatus.download_urls.length > 0 && (
                                <div className='space-y-1 pt-1'>
                                  {toolStatus.download_urls.map((item) => {
                                    const fullUrl = `${origin}${item.url}`
                                    return (
                                      <div
                                        key={item.id}
                                        className='flex items-center justify-between gap-2 rounded border px-2 py-1'
                                      >
                                        <span className='min-w-0 truncate font-mono text-[11px]'>
                                          {item.label}: {item.url}
                                        </span>
                                        <CopyButton
                                          value={fullUrl}
                                          size='sm'
                                          variant='ghost'
                                          className='h-6 shrink-0 px-2 text-xs'
                                        >
                                          {t('Copy')}
                                        </CopyButton>
                                      </div>
                                    )
                                  })}
                                </div>
                              )}
                          </div>
                        )}
                      </div>
                    )
                  })}
                </div>
              </div>
            </>
          )}
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
