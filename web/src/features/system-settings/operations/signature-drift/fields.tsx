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
import { useFormContext, type FieldPath } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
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

import { safeNumberFieldProps } from '../../utils/numeric-field'
import type { SignatureDriftFormValues } from './form'

type Option = { value: string; label: string }

type SelectFieldProps = {
  name: FieldPath<SignatureDriftFormValues>
  label: string
  description?: string
  options: Option[]
}

/** A labelled select bound to one signature drift form field. */
export function SignatureDriftSelectField(props: SelectFieldProps) {
  const { t } = useTranslation()
  const form = useFormContext<SignatureDriftFormValues>()
  return (
    <FormField
      control={form.control}
      name={props.name}
      render={({ field }) => (
        <FormItem>
          <FormLabel>{t(props.label)}</FormLabel>
          <Select
            items={props.options.map((option) => ({
              value: option.value,
              label: t(option.label),
            }))}
            value={String(field.value)}
            onValueChange={field.onChange}
          >
            <FormControl>
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
            </FormControl>
            <SelectContent alignItemWithTrigger={false}>
              <SelectGroup>
                {props.options.map((option) => (
                  <SelectItem key={option.value} value={option.value}>
                    {t(option.label)}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
          {props.description && (
            <FormDescription>{t(props.description)}</FormDescription>
          )}
          <FormMessage />
        </FormItem>
      )}
    />
  )
}

type TextFieldProps = {
  name: FieldPath<SignatureDriftFormValues>
  label: string
  description?: string
  placeholder?: string
}

/** A labelled text input bound to one signature drift form field. */
export function SignatureDriftTextField(props: TextFieldProps) {
  const { t } = useTranslation()
  const form = useFormContext<SignatureDriftFormValues>()
  return (
    <FormField
      control={form.control}
      name={props.name}
      render={({ field }) => (
        <FormItem>
          <FormLabel>{t(props.label)}</FormLabel>
          <FormControl>
            <Input
              value={String(field.value ?? '')}
              onChange={(event) => field.onChange(event.target.value)}
              placeholder={props.placeholder ? t(props.placeholder) : undefined}
            />
          </FormControl>
          {props.description && (
            <FormDescription>{t(props.description)}</FormDescription>
          )}
          <FormMessage />
        </FormItem>
      )}
    />
  )
}

type LimitFieldProps = {
  name: 'max_early_seconds' | 'max_late_seconds'
  unlimitedName: 'early_unlimited' | 'late_unlimited'
  label: string
  description: string
}

/**
 * A drift limit in seconds: a short number input with a switch that turns the
 * limit off. The number is kept while unlimited so it comes back unchanged.
 */
export function SignatureDriftLimitField(props: LimitFieldProps) {
  const { t } = useTranslation()
  const form = useFormContext<SignatureDriftFormValues>()
  const unlimited = form.watch(props.unlimitedName)
  const switchId = `signature-drift-${props.unlimitedName}`
  return (
    <FormField
      control={form.control}
      name={props.name}
      render={({ field }) => (
        <FormItem>
          <FormLabel>{t(props.label)}</FormLabel>
          <div className='flex items-center gap-3'>
            <FormControl>
              <Input
                type='number'
                min={1}
                max={86400}
                step={1}
                className='w-28'
                disabled={unlimited}
                {...safeNumberFieldProps(field)}
              />
            </FormControl>
            <div className='flex items-center gap-2'>
              <Switch
                id={switchId}
                checked={unlimited}
                onCheckedChange={(checked) =>
                  form.setValue(props.unlimitedName, checked, {
                    shouldDirty: true,
                  })
                }
              />
              <Label htmlFor={switchId} className='text-sm font-normal'>
                {t('No limit')}
              </Label>
            </div>
          </div>
          <FormDescription>{t(props.description)}</FormDescription>
          <FormMessage />
        </FormItem>
      )}
    />
  )
}
