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
import { useEffect } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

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
  parseHomePageStyle,
  safeHomepageActionTarget,
  safeHomePageUrl,
  type HomePageStyleConfig,
} from '@/features/home/style-config'

import { FormNavigationGuard } from '../components/form-navigation-guard'
import {
  SettingsForm,
  SettingsFormGrid,
  SettingsFormGridItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useUpdateOption } from '../hooks/use-update-option'

export function HomePageStyleSection({
  defaultValue,
}: {
  defaultValue: string
}) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()
  const form = useForm<HomePageStyleConfig>({
    defaultValues: parseHomePageStyle(defaultValue),
  })
  const style = useWatch({ control: form.control, name: 'style' })
  useEffect(() => {
    form.reset(parseHomePageStyle(defaultValue))
  }, [defaultValue, form])
  const fields: {
    name: Exclude<keyof HomePageStyleConfig, 'style'>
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
  const onSubmit = form.handleSubmit(async (values) => {
    await updateOption.mutateAsync({
      key: 'HomePageStyleConfig',
      value: JSON.stringify(values),
    })
    form.reset(parseHomePageStyle(JSON.stringify(values)))
  })
  return (
    <SettingsSection title={t('Homepage style')}>
      <FormNavigationGuard when={form.formState.isDirty} />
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
            </>
          )}
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
