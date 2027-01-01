<template>
  <AppLayout>
    <div class="space-y-6">
      <SmartOpsPageHeader :title="t('companySites.adminTitle')" :description="t('companySites.adminDescription')">
        <template #badges>
          <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.companyCollaboration" :user-id="auth.user?.id" />
        </template>
      </SmartOpsPageHeader>
      <section v-if="overview" class="grid gap-4 sm:grid-cols-3">
        <div class="card p-5"><p class="text-sm text-muted">{{ t('companySites.dashboard.totalSites') }}</p><strong class="mt-2 block text-2xl">{{ overview.total_sites }}</strong></div>
        <div class="card p-5"><p class="text-sm text-muted">{{ t('companySites.dashboard.activeSites') }}</p><strong class="mt-2 block text-2xl text-emerald-600">{{ overview.active_sites }}</strong></div>
        <div class="card p-5"><p class="text-sm text-muted">{{ t('companySites.dashboard.pendingSites') }}</p><strong class="mt-2 block text-2xl text-amber-600">{{ overview.pending_sites }}</strong></div>
        <div class="card p-5 sm:col-span-3"><div class="grid gap-4 sm:grid-cols-2"><div><p class="text-sm text-muted">{{ t('companySites.dashboard.today') }}</p><p class="mt-2 text-lg font-semibold">{{ overview.today.requests }} {{ t('companySites.dashboard.requests') }} · {{ t('companySites.dashboard.amount') }} {{ overview.today.amount }}</p></div><div><p class="text-sm text-muted">{{ t('companySites.dashboard.last7Days') }}</p><p class="mt-2 text-lg font-semibold">{{ overview.last_7_days.requests }} {{ t('companySites.dashboard.requests') }} · {{ t('companySites.dashboard.amount') }} {{ overview.last_7_days.amount }}</p></div></div></div>
      </section>
      <p v-if="error" role="alert" class="rounded-xl bg-red-50 p-4 text-red-700">{{error}}</p>
      <button v-if="!loaded && !busy" type="button" class="btn btn-secondary" @click="initialize">{{ t('common.retry') }}</button>
      <template v-if="loaded">
 <form class="card flex flex-wrap items-center gap-6 p-6" @submit.prevent="saveTeams"><label class="flex gap-2"><input v-model="settings.teams_enabled" type="checkbox"/>{{t('companySites.teamsEnabled')}}</label><button class="btn btn-primary" :disabled="busy">{{t('companySites.saveSettings')}}</button></form>
 <form class="card space-y-4 p-6" @submit.prevent="saveSettings"><label class="flex gap-2"><input v-model="settings.subsites_enabled" type="checkbox"/>{{t('companySites.subsitesEnabled')}}</label><div class="flex items-center gap-2"><h2 class="text-lg font-semibold">{{t('companySites.title')}}</h2><NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.substationCenter" :user-id="auth.user?.id" /></div>
  <label class="block max-w-xs">{{t('companySites.wallet.days')}}<input v-model.number="settings.commission_freeze_days" required type="number" min="0" max="3650" class="input mt-2 w-full"/></label>
  <label class="block max-w-xs">{{t('companySites.wallet.percent')}}<input v-model.number="settings.commission_platform_percent" required type="number" min="0" max="100" step="0.000001" class="input mt-2 w-full"/></label>
  <label class="block max-w-xs">{{t('companySites.openingFee')}}<input v-model.number="settings.subsite_opening_fee" type="number" min="0" max="100000" step="0.01" class="input mt-2 w-full"/></label><p class="text-sm text-gray-500">{{t('companySites.openingFeeHint')}}</p><label class="block">{{t('companySites.platformSuffixes')}}<textarea v-model="suffixText" rows="3" class="input mt-2 w-full" placeholder="zhake.win"></textarea></label><p class="text-sm text-gray-500">{{t('companySites.platformSuffixesHint')}}</p><label class="block">{{t('companySites.platformReservedPrefixes')}}<textarea v-model="reservedText" rows="4" class="input mt-2 w-full" placeholder="admin"></textarea></label><p class="text-sm text-gray-500">{{t('companySites.platformReservedPrefixesHint')}}</p><label class="block max-w-xs">{{t('companySites.platformPrefixMinLength')}}<input v-model.number="settings.subsite_platform_prefix_min_length" type="number" min="1" max="63" step="1" class="input mt-2 w-full"/></label><p class="text-sm text-gray-500">{{t('companySites.platformPrefixMinLengthHint')}}</p><button class="btn btn-primary" :disabled="busy">{{t('companySites.saveSettings')}}</button></form>
      <form class="card space-y-4 p-6" @submit.prevent="saveDistribution">
        <h2 class="text-lg font-semibold">{{ t('companySites.distribution') }}</h2>
        <p class="text-sm text-muted">{{ t('companySites.distributionHelp') }}</p>
        <div class="grid items-end gap-4 sm:grid-cols-2 lg:grid-cols-4">
          <label>{{ t('companySites.group') }}
            <select v-model.number="policyGroup" class="input mt-2 w-full" :disabled="busy" @change="readPolicy">
              <option v-for="g in groups" :key="g.id" :value="g.id">{{ g.name }}</option>
            </select>
          </label>
          <label class="flex items-center gap-2 py-2"><input v-model="policy.enabled" type="checkbox" :disabled="busy" />{{ t('companySites.distributionEnabled') }}</label>
          <label>{{ t('companySites.floorOverride') }}
            <input v-model.number="policy.minimum" type="number" min="0.000001" max="100" step="0.000001"
              :placeholder="String(currentGroup?.rate_multiplier ?? '')" class="input mt-2 w-full" :disabled="busy" />
          </label>
          <button class="btn btn-primary" :disabled="busy || !currentGroup">{{ t('common.save') }}</button>
        </div>
      </form>
 <div class="card space-y-4 p-6"><h2 class="text-lg font-semibold">{{t('companySites.title')}}</h2><div v-for="s in sites" :key="s.id" class="border-b pb-4 last:border-0"><div class="flex flex-wrap items-center justify-between gap-3"><div><strong>{{s.site_name}}</strong><p class="text-sm text-gray-500">{{t('companySites.owner')}} #{{s.owner_user_id}} · {{t(`companySites.status.${s.status}`)}}<span v-if="s.opening_fee_status==='charged'"> · {{t('companySites.feeStatus.charged')}} {{s.opening_fee_amount}}</span><span v-else-if="s.opening_fee_status==='refunded'"> · {{t('companySites.feeStatus.refunded')}}</span></p></div><div class="flex flex-wrap gap-2"><button class="btn btn-secondary" :disabled="busy" @click="toggleSite(s)">{{ expandedSiteId === s.id ? t('companySites.dashboard.collapse') : t('companySites.dashboard.expand') }}</button><button class="btn btn-secondary" :disabled="busy" @click="selectSite(s)">{{t('companySites.pricing')}}</button><button v-if="s.status!=='active'&&s.status!=='closed'" class="btn btn-primary" :disabled="busy" @click="status(s,'active')">{{t('companySites.approve')}}</button><button v-if="s.status==='active'" class="btn btn-secondary" :disabled="busy" @click="status(s,'suspended')">{{t('companySites.suspend')}}</button></div></div><div v-if="expandedSiteId === s.id" class="mt-4 overflow-x-auto"><table class="w-full text-sm"><thead><tr class="border-b text-left text-muted"><th class="py-2">{{ t('companySites.group') }}</th><th class="py-2">{{ t('companySites.displayName') }}</th><th class="py-2">{{ t('companySites.effectiveSale') }}</th><th class="py-2">{{ t('companySites.dashboard.today') }}</th><th class="py-2">{{ t('companySites.dashboard.last7Days') }}</th></tr></thead><tbody><tr v-for="group in opsGroups[s.id] || []" :key="group.group_id" class="border-b last:border-0"><td class="py-2">{{ group.group_name }}</td><td class="py-2">{{ group.display_name || '—' }}</td><td class="py-2">{{ group.effective_sell_multiplier ?? '—' }}</td><td class="py-2">{{ group.today.requests }} {{ t('companySites.dashboard.requests') }} · {{ t('companySites.dashboard.amount') }} {{ group.today.amount }}</td><td class="py-2">{{ group.last_7_days.requests }} {{ t('companySites.dashboard.requests') }} · {{ t('companySites.dashboard.amount') }} {{ group.last_7_days.amount }}</td></tr></tbody></table><p v-if="!(opsGroups[s.id] || []).length" class="py-3 text-sm text-muted">{{ t('companySites.noGroups') }}</p></div></div></div>
 <template v-if="selected">
      <form class="card space-y-4 p-6" @submit.prevent="saveRate">
        <h2 class="font-semibold">{{ selected.site_name }} · {{ t('companySites.pricing') }}</h2>
        <p class="text-sm text-muted">{{ t('companySites.grantHelp') }}</p>
        <div class="flex flex-wrap items-end gap-4">
          <label class="min-w-0 flex-1 basis-52">{{ t('companySites.group') }}
            <select v-model.number="grantID" class="input mt-2 w-full" :disabled="busy || !available.length">
              <option v-if="!available.length" :value="0" disabled>{{ t(groups.some(g => g.enabled) ? 'companySites.allGranted' : 'companySites.grantUnavailable') }}</option>
              <option v-for="g in available" :key="g.id" :value="g.id">{{ g.name }} · {{ g.minimum ?? g.rate_multiplier }}×</option>
            </select>
          </label>
          <button class="btn btn-primary" :disabled="busy || !available.some(g => g.id === grantID) || selected.status === 'closed'">
            {{ t('companySites.grant') }}
          </button>
        </div>
        <p v-if="!groups.some(g => g.enabled)" class="text-sm text-muted">{{ t('companySites.grantUnavailable') }}</p>
        <ul class="text-sm">
          <li v-for="g in prices" :key="g.group_id" class="flex flex-wrap justify-between gap-2 border-t py-2">
            <span>{{ g.group_name }}<template v-if="g.display_name"> · {{ g.display_name }}</template></span>
            <span v-if="g.self_operated">{{ t('companySites.wallet.self') }}</span>
            <span v-else>{{ t(g.enabled && groups.some(item => item.id === g.group_id && item.enabled) ? 'companySites.granted' : 'companySites.pendingGrant') }}</span>
          </li>
        </ul>
      </form>
 <form class="card grid gap-4 p-6 sm:grid-cols-3" @submit.prevent="settle"><h2 class="font-semibold sm:col-span-3">{{t('companySites.settle')}}</h2><p class="text-sm text-gray-500 sm:col-span-3">{{t('companySites.settleHint')}}</p><label>{{t('companySites.operation')}}<input v-model="operation" minlength="8" maxlength="128" required class="input mt-2 w-full"/></label><label>{{t('companySites.settleStart')}}<input v-model="start" type="datetime-local" required class="input mt-2 w-full"/></label><label>{{t('companySites.settleEnd')}}<input v-model="end" type="datetime-local" required class="input mt-2 w-full"/></label><button class="btn btn-primary sm:col-span-3" :disabled="busy">{{t('companySites.settle')}}</button></form></template>
      <CommissionPanel :sites="sites" @changed="load" />
      </template>
 <TotpStepUpDialog :controller="stepUp"/></div></AppLayout></template>
<script setup lang="ts">
import CommissionPanel from '@/components/user/subsite/CommissionPanel.vue'

import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import SmartOpsPageHeader from '@/components/admin/operations/SmartOpsPageHeader.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore, useAppStore } from '@/stores'
import { apiClient } from '@/api/client'
import { useStepUp, isStepUpCancelled } from '@/composables/useStepUp'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import type { AdminSubsiteGroupOps, AdminSubsiteOpsOverview, Subsite, SubsiteGroup } from '@/api/subsites'
import { extractTeamErrorMessage } from '@/utils/teamFormat'
const {t}=useI18n();const auth=useAuthStore();const app=useAppStore();const stepUp=useStepUp();const busy=ref(false);const error=ref('');const sites=ref<Subsite[]>([]);const selected=ref<Subsite|null>(null);const groups=ref<DistributionGroup[]>([]);const prices=ref<SubsiteGroup[]>([]);const settings=reactive({teams_enabled:false,subsites_enabled:false,commission_freeze_days:7,commission_platform_percent:4,subsite_opening_fee:0,subsite_platform_prefix_min_length:5});const suffixText=ref('');const reservedText=ref('');const operation=ref('');const start=ref('');const end=ref('')
async function action(fn:()=>Promise<unknown>){if(busy.value)return;busy.value=true;error.value='';try{await fn()}catch(e){if(!isStepUpCancelled(e))error.value=extractTeamErrorMessage(e,t('common.error'))}finally{busy.value=false}}
const overview = ref<AdminSubsiteOpsOverview>()
const expandedSiteId = ref<number | null>(null)
const opsGroups = ref<Record<number, AdminSubsiteGroupOps[]>>({})
const toggleSite = (site: Subsite) => action(async () => {
  if (expandedSiteId.value === site.id) {
    expandedSiteId.value = null
    return
  }
  const { data } = await apiClient.get<AdminSubsiteGroupOps[]>(`/admin/subsites/${site.id}/ops-groups`)
  opsGroups.value[site.id] = data
  expandedSiteId.value = site.id
})
interface DistributionGroup {
  id: number
  name: string
  enabled: boolean
  minimum: number | null
  rate_multiplier: number
}
const policyGroup = ref(0)
const grantID = ref(0)
const policy = reactive<{enabled: boolean; minimum: number | ''}>({enabled: false, minimum: ''})
const currentGroup = computed(() => groups.value.find(g => g.id === policyGroup.value))
const available = computed(() => groups.value.filter(g => g.enabled && !prices.value.some(s => s.group_id === g.id && s.enabled)))
function readPolicy() {
  policy.enabled = currentGroup.value?.enabled ?? false
  policy.minimum = currentGroup.value?.minimum ?? ''
}
async function refreshDistribution() {
  groups.value = (await apiClient.get<DistributionGroup[]>('/admin/subsites/distribution')).data
  if (!currentGroup.value) policyGroup.value = groups.value[0]?.id ?? 0
  readPolicy()
  grantID.value = available.value[0]?.id ?? 0
}
async function load() {
  const [teams, list, sub, summary] = await Promise.all([
    apiClient.get('/admin/collaboration/settings'), apiClient.get<Subsite[]>('/admin/subsites'),
    apiClient.get('/admin/subsites/settings'), apiClient.get<AdminSubsiteOpsOverview>('/admin/collaboration/overview')
  ])
  Object.assign(settings, teams.data, sub.data)
  suffixText.value = (sub.data.subsite_platform_domain_suffixes ?? []).join('\n')
  reservedText.value = (sub.data.subsite_platform_reserved_prefixes ?? []).join('\n')
  sites.value = list.data
  overview.value = summary.data
  expandedSiteId.value = null
  selected.value = null
  await refreshDistribution()
}
const saveTeams = () => action(async () => {
  const payload = { teams_enabled: settings.teams_enabled }
  await stepUp.run(() => apiClient.put('/admin/collaboration/settings', payload))
  await app.fetchPublicSettings(true)
  app.showSuccess(t('common.success'))
})
const saveSettings = () => action(async () => {
  const payload = {
    commission_freeze_days: settings.commission_freeze_days,
    commission_platform_percent: settings.commission_platform_percent,
    subsites_enabled: settings.subsites_enabled, subsite_opening_fee: settings.subsite_opening_fee,
    subsite_platform_prefix_min_length: settings.subsite_platform_prefix_min_length,
    subsite_platform_domain_suffixes: suffixText.value.split('\n').map(s => s.trim()).filter(Boolean),
    subsite_platform_reserved_prefixes: reservedText.value.split('\n').map(s => s.trim().toLowerCase()).filter(Boolean)
  }
  await stepUp.run(() => apiClient.put('/admin/subsites/settings', payload))
  await app.fetchPublicSettings(true)
  app.showSuccess(t('common.success'))
})
const saveDistribution = () => action(async () => {
  if (!currentGroup.value) return
  const payload = { group_id: policyGroup.value, enabled: policy.enabled, minimum: policy.minimum === '' ? null : policy.minimum }
  await stepUp.run(() => apiClient.put('/admin/subsites/distribution', payload))
  await refreshDistribution()
  app.showSuccess(t('common.success'))
})
const status=(s:Subsite,value:string)=>action(async()=>{await stepUp.run(()=>apiClient.put(`/admin/subsites/${s.id}/status`,{status:value}));await load()})
async function readGrants(site: Subsite) {
  const result = await apiClient.get<SubsiteGroup[]>(`/admin/subsites/${site.id}/groups`)
  selected.value = site
  prices.value = result.data
  grantID.value = available.value[0]?.id ?? 0
}
const selectSite = (site: Subsite) => action(async () => {
  selected.value = null
  await readGrants(site)
})
const saveRate = () => action(async () => {
  const site = selected.value
  const id = grantID.value
  if (!site || site.status === 'closed' || !available.value.some(g => g.id === id)) return
  await stepUp.run(() => apiClient.put(`/admin/subsites/${site.id}/groups`, { group_ids: [id] }))
  await readGrants(site)
  expandedSiteId.value = null
  await refreshDistribution()
  if (!groups.value.some(g => g.id === id && g.enabled) || !prices.value.some(g => g.group_id === id && g.enabled)) {
    error.value = t('companySites.grantFailed')
    return
  }
  app.showSuccess(t('common.success'))
})
const settle=()=>action(async()=>{if(!selected.value)return;await stepUp.run(()=>apiClient.post(`/admin/subsites/${selected.value?.id}/settle`,{operation_id:operation.value,start:new Date(start.value).toISOString(),end:new Date(end.value).toISOString()}));app.showSuccess(t('common.success'))})
const loaded = ref(false)
const initialize = () => action(async () => {
  await load()
  loaded.value = true
})
onMounted(initialize)
</script>
