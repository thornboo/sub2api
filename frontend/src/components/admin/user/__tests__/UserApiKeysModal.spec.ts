import { enableAutoUnmount, flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import type { AdminUser, ApiKey } from '@/types'
import UserApiKeysModal from '../UserApiKeysModal.vue'

const { getUserApiKeys, getAllGroups, getBatchApiKeysUsage, updateApiKeyGroup } = vi.hoisted(() => ({
  getUserApiKeys: vi.fn(),
  getAllGroups: vi.fn(),
  getBatchApiKeysUsage: vi.fn(),
  updateApiKeyGroup: vi.fn(),
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    users: {
      getUserApiKeys,
    },
    groups: {
      getAll: getAllGroups,
    },
    dashboard: {
      getBatchApiKeysUsage,
    },
    apiKeys: {
      updateApiKeyGroup,
    },
  },
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError: vi.fn(),
    showSuccess: vi.fn(),
  }),
}))

vi.mock('@/utils/format', () => ({ formatDateTime: (value: string) => value }))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => key,
    }),
  }
})

enableAutoUnmount(afterEach)

const makeUser = (id = 7): AdminUser => ({
  id,
  username: id === 7 ? 'target' : `user${id}`,
  email: id === 7 ? 'target@example.com' : `user${id}@example.com`,
  role: 'user',
  balance: 0,
  concurrency: 1,
  status: 'active',
  allowed_groups: [],
  balance_notify_enabled: false,
  balance_notify_threshold: null,
  balance_notify_extra_emails: [],
  created_at: '2026-06-01T00:00:00Z',
  updated_at: '2026-06-01T00:00:00Z',
  notes: '',
})

const makeApiKey = (overrides: Partial<ApiKey> = {}): ApiKey => ({
  id: 11,
  user_id: 7,
  key: 'sk-test-abcdefghijklmnopqrstuvwxyz',
  name: 'prod-key',
  tags: [],
  group_id: null,
  status: 'active',
  ip_whitelist: [],
  ip_blacklist: [],
  last_used_at: null,
  quota: 0,
  quota_used: 0,
  expires_at: null,
  created_at: '2026-06-01T00:00:00Z',
  updated_at: '2026-06-01T00:00:00Z',
  rate_limit_5h: 0,
  rate_limit_1d: 0,
  rate_limit_7d: 0,
  usage_5h: 0,
  usage_1d: 0,
  usage_7d: 0,
  window_5h_start: null,
  window_1d_start: null,
  window_7d_start: null,
  reset_5h_at: null,
  reset_1d_at: null,
  reset_7d_at: null,
  ...overrides,
})

const apiKey = makeApiKey()

function deferred<T = unknown>() {
  let resolve!: (value: T) => void
  let reject!: (error: Error) => void
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}

const keys = (id: number, name: string) => ({ items: [makeApiKey({ id, user_id: id, name })] })

const globalStubs = {
  BaseDialog: {
    props: ['show', 'title'],
    template: '<section v-if="show"><slot /></section>',
  },
  Icon: {
    props: ['name'],
    template: '<span class="icon">{{ name }}</span>',
  },
  GroupBadge: true,
  GroupOptionItem: true,
  AdminApiKeyUsageModal: {
    props: ['show', 'user', 'apiKey'],
    template: '<div v-if="show" data-test="admin-key-usage-modal" :data-api-key-id="apiKey?.id || \'\'">{{ apiKey?.name || user?.email }}</div>',
  },
}

async function settle() {
  await flushPromises()
  await flushPromises()
}

function mountModal(props: Partial<InstanceType<typeof UserApiKeysModal>['$props']> = {}) {
  return mount(UserApiKeysModal, {
    props: {
      show: true,
      user: makeUser(),
      ...props,
    },
    global: { stubs: globalStubs },
  })
}

async function open() {
  const wrapper = mountModal({ show: false, user: makeUser(1) })
  await wrapper.setProps({ show: true })
  return wrapper
}

async function switchUser(wrapper: VueWrapper) {
  await wrapper.setProps({ show: false })
  await wrapper.setProps({ show: true, user: makeUser(2) })
}

describe('UserApiKeysModal', () => {
  beforeEach(() => {
    getUserApiKeys.mockReset()
    getAllGroups.mockReset()
    getBatchApiKeysUsage.mockReset()
    updateApiKeyGroup.mockReset()
    vi.spyOn(console, 'error').mockImplementation(() => {})

    getUserApiKeys.mockResolvedValue({ items: [apiKey] })
    getAllGroups.mockResolvedValue([])
    getBatchApiKeysUsage.mockResolvedValue({
      stats: {
        11: {
          api_key_id: 11,
          today_actual_cost: 1.23,
          total_actual_cost: 4.56,
        },
      },
    })
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('opens an admin key usage modal from the API key list instead of navigating away', async () => {
    const wrapper = mountModal()

    await settle()

    expect(getUserApiKeys).toHaveBeenCalledWith(7)
    expect(getBatchApiKeysUsage).toHaveBeenCalledWith([11])
    expect(wrapper.text()).toContain('$1.2300')
    expect(wrapper.text()).toContain('$4.5600')

    await wrapper.find('button[title="admin.users.viewApiKeyUsageDetails"]').trigger('click')

    expect(wrapper.find('[data-test="admin-key-usage-modal"]').text()).toBe('prod-key')
  })

  it('opens user-wide usage details from the user API keys dialog header', async () => {
    const wrapper = mountModal()

    await settle()

    await wrapper.find('button[title="admin.users.viewUserUsageDetails"]').trigger('click')

    const modal = wrapper.find('[data-test="admin-key-usage-modal"]')
    expect(modal.text()).toBe('target@example.com')
    expect(modal.attributes('data-api-key-id')).toBe('')
  })

  it('reloads API keys when the refresh token changes while open', async () => {
    const wrapper = mountModal({ refreshToken: 0 })

    await settle()
    expect(getUserApiKeys).toHaveBeenCalledTimes(1)

    await wrapper.setProps({ refreshToken: 1 })
    await settle()

    expect(getUserApiKeys).toHaveBeenCalledTimes(2)
    expect(getUserApiKeys).toHaveBeenLastCalledWith(7)
  })

  it('does not display the previous user keys when the next load fails', async () => {
    getUserApiKeys.mockResolvedValueOnce(keys(1, 'first-user-key')).mockRejectedValueOnce(new Error('unavailable'))
    const wrapper = await open(); await settle()
    expect(wrapper.text()).toContain('first-user-key')
    await switchUser(wrapper); await settle()
    expect(wrapper.text()).toContain('user2@example.com')
    expect(wrapper.text()).not.toContain('first-user-key')
  })

  it('does not replace current keys with a late previous response', async () => {
    const old = deferred<ReturnType<typeof keys>>()
    getUserApiKeys.mockReturnValueOnce(old.promise).mockResolvedValueOnce(keys(2, 'current-user-key'))
    const wrapper = await open()
    await switchUser(wrapper); await settle()
    old.resolve(keys(1, 'old-user-key')); await settle()
    expect(wrapper.text()).toContain('current-user-key')
    expect(wrapper.text()).not.toContain('old-user-key')
  })

  it('keeps the current request loading when an obsolete request fails', async () => {
    const old = deferred<ReturnType<typeof keys>>(); const current = deferred<ReturnType<typeof keys>>()
    getUserApiKeys.mockReturnValueOnce(old.promise).mockReturnValueOnce(current.promise)
    const wrapper = await open()
    await switchUser(wrapper)
    old.reject(new Error('obsolete')); await settle()
    expect(wrapper.find('.animate-spin').exists()).toBe(true)
    current.resolve(keys(2, 'current-user-key')); await settle()
    expect(wrapper.text()).toContain('current-user-key')
    expect(wrapper.find('.animate-spin').exists()).toBe(false)
  })

  it('loads keys when the selected user changes while the dialog is open', async () => {
    getUserApiKeys.mockResolvedValueOnce(keys(1, 'first-user-key')).mockResolvedValueOnce(keys(2, 'second-user-key'))
    const wrapper = await open(); await settle()
    await wrapper.setProps({ user: makeUser(2) }); await settle()
    expect(getUserApiKeys).toHaveBeenLastCalledWith(2)
    expect(wrapper.text()).toContain('second-user-key')
    expect(wrapper.text()).not.toContain('first-user-key')
  })
})
