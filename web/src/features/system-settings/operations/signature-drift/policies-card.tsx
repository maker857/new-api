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
import {
  useFieldArray,
  useFormContext,
  useWatch,
  type FieldPath,
} from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { MultiSelect, type Option } from '@/components/multi-select'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { FormField } from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'

import { SettingsCard } from '../../components/settings-card'
import type { SignatureDriftFormValues } from './form'
import {
  POLICY_MODE_LABELS,
  POLICY_MODES,
  newChannelPolicy,
  resolvePolicy,
  type PolicyMode,
} from './policies'
import {
  toIds,
  useAnthropicChannelOptions,
  useUserOptions,
  withSelectedIds,
} from './policy-options'

/** The all-Anthropic-channels choice in the channel picker. */
const ALL_CHANNELS = 'all'

type ModeSelectProps = {
  name: FieldPath<SignatureDriftFormValues>
  ariaLabel: string
}

function ModeSelect(props: ModeSelectProps) {
  const { t } = useTranslation()
  const form = useFormContext<SignatureDriftFormValues>()
  const items = POLICY_MODES.map((mode) => ({
    value: mode,
    label: t(POLICY_MODE_LABELS[mode]),
  }))
  return (
    <FormField
      control={form.control}
      name={props.name}
      render={({ field }) => (
        <Select
          items={items}
          value={String(field.value)}
          onValueChange={field.onChange}
        >
          <SelectTrigger className='w-32' aria-label={props.ariaLabel}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false}>
            <SelectGroup>
              {items.map((item) => (
                <SelectItem key={item.value} value={item.value}>
                  {item.label}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
      )}
    />
  )
}

const MODE_BADGE: Record<PolicyMode, 'secondary' | 'outline' | 'destructive'> =
  {
    off: 'outline',
    notify: 'secondary',
    enforce: 'destructive',
  }

type PolicyBlockProps = {
  index: number
  channelOptions: Option[]
  userOptions: Option[]
  onRemove: () => void
}

function PolicyBlock(props: PolicyBlockProps) {
  const { t } = useTranslation()
  const form = useFormContext<SignatureDriftFormValues>()
  const base = `channel_policies.${props.index}` as const
  const customers = useFieldArray({
    control: form.control,
    name: `${base}.customers`,
  })
  const policy = useWatch({ control: form.control, name: base })
  const channelValues = policy.all_channels
    ? [ALL_CHANNELS]
    : policy.channel_ids.map(String)
  const channelOptions = [
    { value: ALL_CHANNELS, label: t('All Anthropic channels') },
    ...withSelectedIds(
      props.channelOptions,
      policy.channel_ids,
      (id) => `#${id}`
    ),
  ]

  const onChannelsChange = (values: string[]) => {
    // Picking "all" replaces specific channels, and the other way round.
    const pickedAll = values.includes(ALL_CHANNELS) && !policy.all_channels
    const allChannels =
      pickedAll || (values.length === 1 && values[0] === ALL_CHANNELS)
    form.setValue(`${base}.all_channels`, allChannels, { shouldDirty: true })
    form.setValue(
      `${base}.channel_ids`,
      allChannels ? [] : toIds(values.filter((v) => v !== ALL_CHANNELS)),
      { shouldDirty: true }
    )
  }

  const othersLabel =
    customers.fields.length > 0 ? t('Other customers') : t('All customers')

  return (
    <div className='space-y-3 rounded-lg border p-3'>
      <div className='flex flex-wrap items-center gap-2'>
        <FormField
          control={form.control}
          name={`${base}.enabled`}
          render={({ field }) => (
            <Switch
              checked={field.value}
              onCheckedChange={field.onChange}
              aria-label={t('Enable this channel policy')}
            />
          )}
        />
        <FormField
          control={form.control}
          name={`${base}.name`}
          render={({ field }) => (
            <Input
              className='w-44'
              placeholder={t('Policy name')}
              aria-label={t('Policy name')}
              {...field}
            />
          )}
        />
        <div className='min-w-64 flex-1'>
          <MultiSelect
            options={channelOptions}
            selected={channelValues}
            onChange={onChannelsChange}
            placeholder={t('Choose channels')}
          />
        </div>
        <div className='w-56'>
          <MultiSelect
            options={policy.models.map((model) => ({
              value: model,
              label: model,
            }))}
            selected={policy.models}
            onChange={(values) =>
              form.setValue(`${base}.models`, values, { shouldDirty: true })
            }
            allowCreate
            placeholder={t('All models')}
          />
        </div>
        <Button
          type='button'
          variant='ghost'
          size='sm'
          className='text-destructive'
          onClick={props.onRemove}
        >
          {t('Delete policy')}
        </Button>
      </div>

      <Table>
        <TableHeader>
          <TableRow>
            <TableHead className='w-1/2'>{t('Customers')}</TableHead>
            <TableHead>{t('Time check')}</TableHead>
            <TableHead>{t('Authenticity check')}</TableHead>
            <TableHead className='w-16' />
          </TableRow>
        </TableHeader>
        <TableBody>
          {customers.fields.map((row, rowIndex) => (
            <TableRow key={row.id}>
              <TableCell>
                <FormField
                  control={form.control}
                  name={`${base}.customers.${rowIndex}.user_ids`}
                  render={({ field }) => (
                    <MultiSelect
                      options={withSelectedIds(
                        props.userOptions,
                        field.value,
                        (id) => `#${id}`
                      )}
                      selected={field.value.map(String)}
                      onChange={(values) => field.onChange(toIds(values))}
                      allowCreate
                      placeholder={t('Search users or type a user ID')}
                    />
                  )}
                />
              </TableCell>
              <TableCell>
                <ModeSelect
                  name={`${base}.customers.${rowIndex}.drift_mode`}
                  ariaLabel={t('Time check')}
                />
              </TableCell>
              <TableCell>
                <ModeSelect
                  name={`${base}.customers.${rowIndex}.verify_mode`}
                  ariaLabel={t('Authenticity check')}
                />
              </TableCell>
              <TableCell>
                <Button
                  type='button'
                  variant='ghost'
                  size='sm'
                  className='text-destructive'
                  onClick={() => customers.remove(rowIndex)}
                >
                  {t('Delete')}
                </Button>
              </TableCell>
            </TableRow>
          ))}
          <TableRow className='bg-muted/40'>
            <TableCell>
              <div className='font-medium'>{othersLabel}</div>
              <div className='text-muted-foreground text-xs'>
                {customers.fields.length > 0
                  ? t('Every user not listed above')
                  : t('No customer is listed, so this applies to every user')}
              </div>
            </TableCell>
            <TableCell>
              <ModeSelect
                name={`${base}.others.drift_mode`}
                ariaLabel={`${othersLabel} ${t('Time check')}`}
              />
            </TableCell>
            <TableCell>
              <ModeSelect
                name={`${base}.others.verify_mode`}
                ariaLabel={`${othersLabel} ${t('Authenticity check')}`}
              />
            </TableCell>
            <TableCell />
          </TableRow>
        </TableBody>
      </Table>
      <Button
        type='button'
        variant='outline'
        size='sm'
        onClick={() =>
          customers.append({
            user_ids: [],
            drift_mode: 'enforce',
            verify_mode: 'enforce',
          })
        }
      >
        {t('Add customer row')}
      </Button>
    </div>
  )
}

function PolicyPreview(props: { channelOptions: Option[] }) {
  const { t } = useTranslation()
  const form = useFormContext<SignatureDriftFormValues>()
  const policies = useWatch({ control: form.control, name: 'channel_policies' })
  const [userId, setUserId] = useState('')
  const [channelId, setChannelId] = useState('')
  const [model, setModel] = useState('')
  const user = Number(userId)
  const channel = Number(channelId.replace(/^#/, ''))
  const ready =
    Number.isInteger(user) &&
    user > 0 &&
    Number.isInteger(channel) &&
    channel > 0
  const result = ready
    ? resolvePolicy(policies, channel, user, model.trim())
    : null

  let rowLabel = ''
  if (result) {
    if (result.row !== null) {
      rowLabel = t('Customer row {{row}}', { row: result.row })
    } else if (result.hasCustomerRows) {
      rowLabel = t('Other customers')
    } else {
      rowLabel = t('All customers')
    }
  }

  return (
    <div className='space-y-2'>
      <div className='text-sm font-medium'>{t('Which row applies')}</div>
      <div className='flex flex-wrap items-end gap-2'>
        <div className='space-y-1'>
          <Label htmlFor='signature-policy-preview-user'>{t('User ID')}</Label>
          <Input
            id='signature-policy-preview-user'
            className='w-32'
            inputMode='numeric'
            value={userId}
            onChange={(event) => setUserId(event.target.value)}
          />
        </div>
        <div className='space-y-1'>
          <Label htmlFor='signature-policy-preview-channel'>
            {t('Channel ID')}
          </Label>
          <Input
            id='signature-policy-preview-channel'
            className='w-32'
            inputMode='numeric'
            list='signature-policy-channel-list'
            value={channelId}
            onChange={(event) => setChannelId(event.target.value)}
          />
          <datalist id='signature-policy-channel-list'>
            {props.channelOptions.map((option) => (
              <option key={option.value} value={option.value}>
                {option.label}
              </option>
            ))}
          </datalist>
        </div>
        <div className='space-y-1'>
          <Label htmlFor='signature-policy-preview-model'>
            {t('Model (optional)')}
          </Label>
          <Input
            id='signature-policy-preview-model'
            className='w-48'
            value={model}
            onChange={(event) => setModel(event.target.value)}
          />
        </div>
      </div>
      {ready && (
        <div
          className='bg-muted/40 rounded-md border p-3 text-sm'
          role='status'
        >
          {result ? (
            <div className='flex flex-wrap items-center gap-2'>
              <span>
                {t('Applies')}:{' '}
                <b>{result.policyName || t('Unnamed policy')}</b> → {rowLabel}
              </span>
              <span>{t('Time check')}</span>
              <Badge variant={MODE_BADGE[result.drift]}>
                {t(POLICY_MODE_LABELS[result.drift])}
              </Badge>
              <span>{t('Authenticity check')}</span>
              <Badge variant={MODE_BADGE[result.verify]}>
                {t(POLICY_MODE_LABELS[result.verify])}
              </Badge>
            </div>
          ) : (
            t('No channel policy applies; signatures are not checked.')
          )}
        </div>
      )}
    </div>
  )
}

/**
 * Channel-first configuration of both signature checks: each policy picks
 * channels, then sets each check per customer row, with a final row for every
 * other customer.
 */
export function SignaturePoliciesCard() {
  const { t } = useTranslation()
  const form = useFormContext<SignatureDriftFormValues>()
  const policies = useFieldArray({
    control: form.control,
    name: 'channel_policies',
  })
  const channels = useAnthropicChannelOptions()
  const users = useUserOptions()
  const channelOptions = channels.data ?? []
  const userOptions = users.data ?? []
  // Field-array level issues are stored under `root` by react-hook-form.
  const arrayError = form.formState.errors.channel_policies
  const policiesError = arrayError?.root?.message ?? arrayError?.message

  return (
    <SettingsCard
      title={t('Channel check policies')}
      description={t(
        'Choose channels first, then set each check per customer. Without listed customers one row applies to all customers; once customers are listed, that row applies to every other customer. Channels in no policy are not checked. Only Anthropic channels are checked.'
      )}
    >
      <div className='space-y-4'>
        {policies.fields.map((policy, index) => (
          <PolicyBlock
            key={policy.id}
            index={index}
            channelOptions={channelOptions}
            userOptions={userOptions}
            onRemove={() => policies.remove(index)}
          />
        ))}
        {policies.fields.length === 0 && (
          <div className='text-muted-foreground text-sm'>
            {t('No channel policy yet; signatures are not checked.')}
          </div>
        )}
        {policiesError && (
          <p className='text-destructive text-sm' role='alert'>
            {policiesError}
          </p>
        )}
        <Button
          type='button'
          variant='outline'
          onClick={() => policies.append(newChannelPolicy())}
        >
          {t('Add channel policy')}
        </Button>
        <PolicyPreview channelOptions={channelOptions} />
      </div>
    </SettingsCard>
  )
}
