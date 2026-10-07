<template>
  <div class="p-2.5 sm:p-3">
    <div
      v-if="loading"
      class="model-card-grid"
      aria-busy="true"
      :aria-label="t('common.loading')"
    >
      <div
        v-for="index in 6"
        :key="index"
        class="h-48 animate-pulse rounded-xl border border-stone-200/80 bg-stone-50/70 dark:border-white/10 dark:bg-white/[0.025]"
      />
    </div>

    <div v-else-if="cards.length === 0" class="py-16 text-center">
      <div class="mx-auto flex h-14 w-14 items-center justify-center rounded-2xl border border-stone-200 bg-stone-50 dark:border-white/10 dark:bg-white/[0.035]">
        <Icon name="inbox" size="xl" class="text-stone-400 dark:text-stone-500" />
      </div>
      <p class="mt-4 text-sm text-stone-500 dark:text-stone-400">{{ emptyLabel }}</p>
    </div>

    <div v-else class="space-y-5">
      <section
        v-for="section in groupSections"
        :key="section.group.id"
        data-testid="available-model-group-section"
        :data-group-id="section.group.id"
        :aria-labelledby="`available-model-group-${section.group.id}`"
      >
        <div class="mb-2.5 flex min-w-0 items-start gap-2.5 px-0.5">
          <span class="mt-0.5 h-5 w-1 shrink-0 rounded-full bg-emerald-500/80 dark:bg-emerald-400/70" />
          <div class="flex min-w-0 flex-1 flex-wrap items-center gap-x-2.5 gap-y-1.5">
            <h2 :id="`available-model-group-${section.group.id}`" class="min-w-0 max-w-full" :title="section.group.name">
              <span class="inline-flex max-w-full items-center gap-1.5 rounded-md bg-stone-100 px-2 py-0.5 text-xs font-medium text-emerald-700 dark:bg-white/[0.08] dark:text-emerald-300">
                <PlatformIcon :platform="section.group.platform as GroupPlatform" size="sm" />
                <span class="truncate">{{ section.group.name }}</span>
              </span>
            </h2>
            <Popover v-for="rate in section.rates" :key="rate.kind">
              <PopoverTrigger as-child>
                <button
                  type="button"
                  data-testid="group-rate-badge"
                  :data-rate-kind="rate.kind"
                  class="inline-flex shrink-0 items-center gap-1 rounded-md border border-stone-200/80 bg-stone-100/70 px-1.5 py-1 text-[10px] leading-none text-stone-500 transition hover:border-stone-300 hover:text-stone-700 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-emerald-500/50 dark:border-white/10 dark:bg-white/[0.04] dark:text-stone-400 dark:hover:border-white/20 dark:hover:text-stone-200"
                >
                  {{ t(`availableChannels.modelMarketplace.groupRate.${rate.kind}`) }}
                  <span class="font-mono font-semibold text-stone-700 dark:text-stone-200">{{ formatRateMultiplier(rate.value) }}</span>
                  <Icon name="infoCircle" size="xs" aria-hidden="true" />
                </button>
              </PopoverTrigger>
              <PopoverContent
                side="bottom"
                align="start"
                class="w-72 max-w-[calc(100vw-2rem)] rounded-lg p-3 text-xs leading-relaxed"
                :aria-label="t(`availableChannels.modelMarketplace.groupRate.${rate.kind}`)"
              >
                <p class="font-medium">{{ t(`availableChannels.modelMarketplace.groupRate.${rate.kind}`) }} {{ formatRateMultiplier(rate.value) }}</p>
                <p v-if="rate.kind === 'user'" class="mt-1 text-stone-500 dark:text-stone-400">
                  {{ t('availableChannels.modelMarketplace.groupRate.defaultRate', { rate: formatRateMultiplier(section.group.rate_multiplier ?? 1) }) }}
                </p>
                <p v-if="rate.kind === 'image'" class="mt-1 text-stone-500 dark:text-stone-400">
                  {{ t('availableChannels.modelMarketplace.groupRate.imageHint') }}
                </p>
                <p v-if="rate.kind === 'video'" class="mt-1 text-stone-500 dark:text-stone-400">
                  {{ t('availableChannels.modelMarketplace.groupRate.videoHint') }}
                </p>
                <p class="mt-2 text-stone-600 dark:text-stone-300">{{ t('availableChannels.modelMarketplace.groupRate.priceHint') }}</p>
              </PopoverContent>
            </Popover>
            <span class="shrink-0 text-[10px] font-medium text-stone-400 dark:text-stone-500">
              {{ t('availableChannels.modelMarketplace.groupModelCount', { count: section.cards.length }) }}
            </span>
            <span class="h-px min-w-4 flex-1 bg-stone-200/80 dark:bg-white/[0.08]" />
          </div>
        </div>
        <p
          v-if="section.group.description"
          class="-mt-1 mb-2.5 line-clamp-2 px-0.5 text-xs leading-5 text-stone-500 dark:text-stone-400"
        >
          {{ section.group.description }}
        </p>

        <div class="model-card-grid">
          <article
            v-for="card in section.cards"
            :key="card.id"
            data-testid="available-model-card"
            class="group flex min-w-0 flex-col rounded-xl border border-stone-200/80 bg-white/90 p-3 shadow-sm shadow-stone-950/[0.025] transition duration-150 hover:border-stone-300 hover:shadow-md hover:shadow-stone-950/[0.05] dark:border-white/[0.09] dark:bg-white/[0.025] dark:shadow-black/20 dark:hover:border-white/15 dark:hover:bg-white/[0.04]"
            :aria-label="t('availableChannels.modelMarketplace.groupCardLabel', { name: card.name, group: card.group.name })"
          >
            <header class="flex min-w-0 items-start gap-2.5">
              <div class="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border border-stone-200/80 bg-stone-100/80 text-stone-600 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-stone-300">
                <ModelIcon :model="card.name" size="20px" monochrome />
              </div>

              <div class="min-w-0 flex-1">
                <div class="flex min-w-0 items-center gap-1">
                  <h3 class="truncate font-mono text-[13px] font-bold leading-5 text-stone-950 dark:text-white" :title="card.name">
                    {{ card.name }}
                  </h3>
                  <button
                    type="button"
                    class="shrink-0 rounded p-0.5 text-stone-400 opacity-60 transition hover:bg-stone-100 hover:text-stone-700 group-hover:opacity-100 focus-visible:opacity-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-emerald-500/50 dark:hover:bg-white/[0.08] dark:hover:text-stone-200"
                    :aria-label="t('availableChannels.modelMarketplace.copyModel', { name: card.name })"
                    :title="t('availableChannels.modelMarketplace.copyModel', { name: card.name })"
                    @click="copyModel(card.name)"
                  >
                    <Icon name="copy" size="xs" />
                  </button>
                </div>

                <div class="mt-1 flex min-w-0 items-center gap-1.5 overflow-hidden">
                  <span
                    v-for="platform in card.platforms"
                    :key="platform"
                    class="inline-flex shrink-0 items-center gap-1 rounded bg-stone-100 px-1.5 py-px text-[9px] font-medium uppercase tracking-wide text-stone-500 dark:bg-white/[0.05] dark:text-stone-400"
                  >
                    <PlatformIcon :platform="platform as GroupPlatform" size="xs" />
                    {{ platformLabel(platform) }}
                  </span>
                </div>
              </div>
            </header>

            <section :class="card.pricingOptions.length === 1 && card.pricingOptions[0]?.billing_mode === BILLING_MODE_TOKEN ? 'mt-4' : 'mt-2.5 rounded-lg bg-stone-50 px-2.5 py-2.5 dark:bg-black/15'">
              <template v-if="card.pricingOptions.length === 1">
                <div v-if="card.pricingOptions[0]">
                  <template v-if="card.pricingOptions[0]?.billing_mode === BILLING_MODE_TOKEN">
                    <div class="grid grid-cols-2 gap-2">
                      <div
                        v-for="price in tokenHeadlinePriceRows(card)"
                        :key="price.key"
                        class="grid min-w-0 grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-2 rounded-lg bg-stone-50 p-3 dark:bg-white/[0.04]"
                      >
                        <div class="text-[10px] font-medium text-stone-500 dark:text-stone-400">
                          {{ price.label }}
                        </div>
                        <strong
                          :data-testid="`effective-${price.key}-price`"
                          class="mt-0.5 block truncate text-right font-mono text-lg font-bold leading-6 tracking-tight text-emerald-700 dark:text-emerald-300"
                        >
                          {{ formatCompactTokenPrice(displayPrice(card, price.value, card.pricingOptions[0])) }}
                        </strong>
                        <div
                          v-if="showOriginalPrice(card, price.value, card.pricingOptions[0])"
                          class="col-span-2 mt-0.5 flex min-w-0 items-baseline justify-end gap-1 text-[10px] text-stone-400 dark:text-stone-500"
                        >
                          <span>{{ t('availableChannels.modelMarketplace.originalPrice') }}</span>
                          <del
                            :data-testid="`original-${price.key}-price`"
                            class="truncate font-mono decoration-stone-400/80 dark:decoration-stone-500"
                          >
                            {{ formatCompactTokenPrice(price.value) }}
                          </del>
                        </div>
                      </div>
                    </div>

                    <div class="mt-2.5 flex min-w-0 items-center justify-between gap-2 border-t border-stone-200/80 pt-2 dark:border-white/[0.08]">
                      <div class="min-w-0 truncate text-[9px] text-stone-400 dark:text-stone-500">
                        <span class="font-semibold uppercase tracking-[0.1em]">
                          {{ formatBillingMode(card.pricingOptions[0], pricingLabels) }}
                        </span>
                        <span class="ml-1">{{ pricingUnit(card.pricingOptions[0]) }}</span>
                      </div>

                      <span
                        v-if="!runtimeMetrics?.[card.id] && isDiscountedPrice(card, card.pricingOptions[0])"
                        data-testid="price-discount"
                        class="shrink-0 rounded-full bg-emerald-100 px-2 py-0.5 text-[10px] font-semibold text-emerald-700 dark:bg-emerald-500/10 dark:text-emerald-300"
                      >
                        {{ t('availableChannels.modelMarketplace.savings', { percent: discountPercent(card, card.pricingOptions[0]) }) }}
                      </span>
                    </div>

                    <div
                      v-if="reasoningEffortMultipliers(card.pricingOptions[0]).length"
                      class="mt-2 flex flex-wrap gap-1"
                    >
                      <span
                        v-for="[effort, multiplier] in reasoningEffortMultipliers(card.pricingOptions[0])"
                        :key="effort"
                        data-testid="reasoning-effort-multiplier"
                        :data-reasoning-effort="effort"
                        class="inline-flex items-center rounded-full border border-stone-200 bg-white px-2 py-0.5 text-[10px] font-semibold text-stone-600 shadow-sm dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-stone-300"
                        :title="t('modelPlaza.table.reasoningMultiplierHint', { effort, multiplier })"
                      >
                        {{ t('modelPlaza.table.reasoningMultiplierBadge', { effort, multiplier }) }}
                      </span>
                    </div>

                    <Popover v-if="hasTimePricing(card.pricingOptions[0])">
                      <PopoverTrigger as-child>
                        <button
                          type="button"
                          data-testid="time-pricing-trigger"
                          class="group/time-pricing mt-2.5 flex w-full items-center justify-between gap-2 rounded-lg border border-stone-200/80 bg-white/70 px-2 py-1.5 text-[10px] font-semibold text-stone-600 transition hover:border-stone-300 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-emerald-500/50 dark:border-white/[0.08] dark:bg-white/[0.03] dark:text-stone-300 dark:hover:border-white/20"
                        >
                          <span class="inline-flex min-w-0 items-center gap-1.5">
                            <Icon name="clock" size="xs" class="shrink-0 text-emerald-600 dark:text-emerald-300" />
                            <span class="truncate">{{ t('availableChannels.modelMarketplace.timePricing.title') }}</span>
                            <span class="truncate font-mono text-stone-400 dark:text-stone-500">
                              {{ card.pricingOptions[0].time_pricing?.timezone }}
                            </span>
                          </span>
                          <Icon name="chevronDown" size="xs" class="shrink-0 text-stone-400 transition-transform group-data-[state=open]/time-pricing:rotate-180" />
                        </button>
                      </PopoverTrigger>

                      <PopoverContent
                        data-testid="time-pricing-popover"
                        side="bottom"
                        align="start"
                        :collision-padding="16"
                        :aria-label="`${card.name} · ${t('availableChannels.modelMarketplace.timePricing.title')}`"
                        class="flex max-h-[min(80dvh,var(--reka-popover-content-available-height))] w-max max-w-[calc(100vw-2rem)] flex-col overflow-hidden rounded-xl"
                      >
                        <div class="flex shrink-0 items-start justify-between gap-3 border-b border-stone-200/80 px-3 py-2.5 dark:border-white/[0.08]">
                          <div class="min-w-0">
                            <p class="text-xs font-semibold">
                              {{ t('availableChannels.modelMarketplace.timePricing.title') }}
                              <span class="ml-1 font-normal text-stone-500 dark:text-stone-400">{{ pricingUnit(card.pricingOptions[0]) }}</span>
                            </p>
                            <p class="mt-0.5 break-words font-mono text-[10px] text-stone-500 dark:text-stone-400">{{ card.name }} · {{ card.pricingOptions[0].time_pricing?.timezone }}</p>
                          </div>
                          <PopoverClose
                            :aria-label="t('common.close')"
                            class="shrink-0 rounded p-1 text-stone-400 transition hover:bg-stone-100 hover:text-stone-600 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-emerald-500/50 dark:hover:bg-white/10 dark:hover:text-stone-200"
                          >
                            <Icon name="x" size="sm" aria-hidden="true" />
                          </PopoverClose>
                        </div>
                        <div class="min-h-0 overflow-auto overscroll-contain">
                          <table class="w-full text-left text-[11px]">
                            <thead class="bg-stone-50/80 text-[9px] uppercase tracking-wide text-stone-400 dark:bg-black/10 dark:text-stone-500">
                              <tr>
                                <th class="whitespace-nowrap px-2 py-1 font-semibold">{{ t('availableChannels.modelMarketplace.timePricing.window') }}</th>
                                <th class="whitespace-nowrap px-2 py-1 font-semibold">{{ t('availableChannels.modelMarketplace.timePricing.type') }}</th>
                                <th class="whitespace-nowrap px-2 py-1 text-right font-semibold">
                                  {{ t(hasImageTokenPrices(card.pricingOptions[0]) ? 'availableChannels.modelMarketplace.reference.textInput' : 'availableChannels.pricing.inputPrice') }}
                                </th>
                                <th class="whitespace-nowrap px-2 py-1 text-right font-semibold">
                                  {{ t(hasImageTokenPrices(card.pricingOptions[0]) ? 'availableChannels.modelMarketplace.reference.textOutput' : 'availableChannels.pricing.outputPrice') }}
                                </th>
                                <th class="whitespace-nowrap px-2 py-1 text-right font-semibold">{{ t('availableChannels.modelMarketplace.timePricing.cacheWrite') }}</th>
                                <th v-if="card.pricingOptions[0].cache_write_1h_price != null" class="whitespace-nowrap px-2 py-1 text-right font-semibold">{{ t('availableChannels.modelMarketplace.timePricing.cacheWrite1h') }}</th>
                                <th class="whitespace-nowrap px-2 py-1 text-right font-semibold">{{ t('availableChannels.modelMarketplace.timePricing.cacheRead') }}</th>
                              </tr>
                            </thead>
                            <tbody class="divide-y divide-stone-200/70 dark:divide-white/[0.07]">
                              <tr
                                v-for="row in timePricingRows(card, card.pricingOptions[0])"
                                :key="row.id"
                                :class="[
                                  row.active ? 'bg-emerald-50/80 dark:bg-emerald-500/10' : '',
                                ]"
                                data-testid="time-pricing-row"
                              >
                                <td class="whitespace-nowrap px-2 py-1.5 font-mono text-stone-700 dark:text-stone-200">
                                  <span class="inline-flex items-center gap-1">
                                    <Icon
                                      v-if="row.active"
                                      name="checkCircle"
                                      size="xs"
                                      class="shrink-0 text-emerald-600 dark:text-emerald-300"
                                    />
                                    <span>{{ row.windowLabel }}</span>
                                    <span v-if="row.active" class="font-sans text-[9px] font-semibold text-emerald-700 dark:text-emerald-300">
                                      {{ t('availableChannels.modelMarketplace.timePricing.active') }}
                                    </span>
                                  </span>
                                </td>
                                <td class="whitespace-nowrap px-2 py-1.5">
                                  <span class="inline-flex items-center rounded-full bg-stone-100 px-1.5 py-0.5 text-[9px] font-semibold text-stone-600 dark:bg-white/[0.07] dark:text-stone-300">
                                    {{ row.label }} · {{ formatRateMultiplier(row.multiplier) }}
                                  </span>
                                </td>
                                <td class="whitespace-nowrap px-2 py-1.5 text-right font-mono text-stone-800 dark:text-stone-100">{{ formatTimePricingTokenPrice(row.inputPrice) }}</td>
                                <td class="whitespace-nowrap px-2 py-1.5 text-right font-mono text-stone-800 dark:text-stone-100">{{ formatTimePricingTokenPrice(row.outputPrice) }}</td>
                                <td class="whitespace-nowrap px-2 py-1.5 text-right font-mono text-stone-800 dark:text-stone-100">{{ formatTimePricingTokenPrice(row.cacheWritePrice) }}</td>
                                <td v-if="card.pricingOptions[0].cache_write_1h_price != null" class="whitespace-nowrap px-2 py-1.5 text-right font-mono text-stone-800 dark:text-stone-100">{{ formatTimePricingTokenPrice(row.cacheWrite1hPrice) }}</td>
                                <td class="whitespace-nowrap px-2 py-1.5 text-right font-mono text-stone-800 dark:text-stone-100">{{ formatTimePricingTokenPrice(row.cacheReadPrice) }}</td>
                              </tr>
                            </tbody>
                          </table>
                        </div>
                      </PopoverContent>
                    </Popover>
                  </template>

                  <div v-else class="flex min-h-7 items-center justify-between gap-2">
                    <div class="min-w-0">
                      <span class="text-[9px] font-semibold uppercase tracking-[0.1em] text-stone-400 dark:text-stone-500">
                        {{ formatBillingMode(card.pricingOptions[0], pricingLabels) }}
                      </span>
                      <span class="ml-1 text-[9px] text-stone-400 dark:text-stone-500">{{ pricingUnit(card.pricingOptions[0]) }}</span>
                      <div
                        v-if="reasoningEffortMultipliers(card.pricingOptions[0]).length"
                        class="mt-1 flex flex-wrap gap-1"
                      >
                        <span
                          v-for="[effort, multiplier] in reasoningEffortMultipliers(card.pricingOptions[0])"
                          :key="effort"
                          data-testid="reasoning-effort-multiplier"
                          :data-reasoning-effort="effort"
                          class="inline-flex items-center rounded-full border border-stone-200 bg-white px-2 py-0.5 text-[10px] font-semibold text-stone-600 shadow-sm dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-stone-300"
                          :title="t('modelPlaza.table.reasoningMultiplierHint', { effort, multiplier })"
                        >
                          {{ t('modelPlaza.table.reasoningMultiplierBadge', { effort, multiplier }) }}
                        </span>
                      </div>
                    </div>
                    <div class="shrink-0 font-mono text-[13px] font-semibold text-emerald-700 dark:text-emerald-300">
                      {{ requestPrice(card, card.pricingOptions[0]) }}
                    </div>
                  </div>
                  <AvailableModelTierPricing
                    v-if="card.pricingOptions[0].intervals.length"
                    :model-name="card.name"
                    :pricing="scalePricing(card.pricingOptions[0], effectiveDisplayMultiplier(card, card.pricingOptions[0]))"
                    :unit="pricingUnit(card.pricingOptions[0])"
                  />
                </div>
                <div v-else class="flex min-h-7 items-center text-xs text-stone-500 dark:text-stone-400">
                  {{ pricingLabels.noPricing }}
                </div>
              </template>

              <div v-else class="flex min-h-7 items-center justify-between gap-2">
                <div class="min-w-0">
                  <div class="text-xs font-semibold text-stone-800 dark:text-stone-200">
                    {{ t('availableChannels.modelMarketplace.priceVariants', { count: card.pricingOptions.length }) }}
                  </div>
                  <p class="truncate text-[9px] text-stone-500 dark:text-stone-400">
                    {{ t('availableChannels.modelMarketplace.priceVariantsHint') }}
                  </p>
                </div>
                <Icon name="arrowsUpDown" size="sm" class="shrink-0 text-stone-400" />
              </div>
            </section>

            <div v-if="tokenDetailPriceRows(card).length" data-testid="token-price-details" class="mt-3 space-y-1.5 text-[11px]">
              <div
                v-for="price in tokenDetailPriceRows(card)"
                :key="price.key"
                :data-testid="`detail-${price.key}-price`"
                class="flex items-center justify-between gap-2"
              >
                <span class="text-stone-500 dark:text-stone-400">{{ price.label }}</span>
                <span class="font-mono text-stone-700 dark:text-stone-300">{{ formatCompactTokenPrice(price.value) }} <span class="text-[10px] text-stone-400">{{ pricingLabels.unitPerMillion }}</span></span>
              </div>
            </div>

            <div class="flex-1">
              <p
                v-if="card.hasSchedulableAccount === false || runtimeMetrics?.[card.id]?.hasSchedulableAccount === false"
                data-testid="model-availability-notice"
                class="mt-2.5 flex items-start gap-2 rounded-lg border border-amber-300/70 bg-amber-50 px-3 py-2.5 text-xs font-semibold leading-5 text-amber-800 dark:border-amber-400/25 dark:bg-amber-400/10 dark:text-amber-300"
              >
                <Icon
                  name="exclamationTriangle"
                  size="sm"
                  class="mt-0.5 shrink-0"
                  aria-hidden="true"
                />
                <span>{{ t('availableChannels.modelMarketplace.availability.noAccounts') }}</span>
              </p>
            </div>

            <footer class="mt-2.5 flex min-w-0 items-start gap-2 border-t border-stone-200/80 pt-2 dark:border-white/[0.08]">
              <span class="w-10 shrink-0 whitespace-nowrap pt-0.5 text-[10px] text-stone-400 dark:text-stone-500">{{ t('availableChannels.modelMarketplace.apiEndpoints') }}</span>
              <div v-if="card.endpoints.length" class="flex min-w-0 flex-1 flex-wrap items-center gap-1">
                <button
                  v-for="endpoint in card.endpoints"
                  :key="`${endpoint.protocol}:${endpoint.path}`"
                  type="button"
                  class="inline-flex shrink-0 items-center gap-1 rounded bg-stone-100 px-1.5 py-0.5 font-mono text-[9px] font-medium text-stone-600 transition hover:bg-stone-200 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-emerald-500/40 focus-visible:ring-offset-1 dark:bg-white/[0.06] dark:text-stone-300 dark:hover:bg-white/10 dark:focus-visible:ring-offset-stone-950"
                  :aria-label="t('availableChannels.endpoints.copyHint', { path: endpoint.path })"
                  :title="`${endpointLabel(endpoint.protocol)} · ${endpoint.path}`"
                  @click="copyEndpoint(endpoint.path)"
                >
                  <span class="h-1 w-1 rounded-full bg-current opacity-70" />
                  {{ endpoint.path }}
                </button>
              </div>
              <div v-else class="flex min-w-0 items-center gap-1.5 text-[10px] text-stone-400 dark:text-stone-500">
                <span class="h-1 w-1 shrink-0 rounded-full bg-stone-300 dark:bg-stone-600" />
                {{ t('availableChannels.modelMarketplace.endpointUnavailable') }}
              </div>
            </footer>
            <AvailableModelRuntimeMetrics
              v-if="runtimeMetrics?.[card.id]"
              :metrics="runtimeMetrics[card.id]!"
              :throughput="runtimeMetrics[card.id]?.throughputTokensPerSecond ?? undefined"
              :savings="isDiscountedPrice(card) ? Number(discountPercent(card)) : undefined"
            />
          </article>
        </div>
      </section>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, watch } from 'vue'
import { useDocumentVisibility, useNow } from '@vueuse/core'
import { useI18n } from 'vue-i18n'
import { PopoverClose } from 'reka-ui'

import type { UserAvailableGroup, UserSupportedEndpoint, UserSupportedModelPricing } from '@/api/channels'
import AvailableModelTierPricing from './AvailableModelTierPricing.vue'
import AvailableModelRuntimeMetrics from './AvailableModelRuntimeMetrics.vue'
import type { ModelRuntimeMetrics } from './modelRuntimeMetrics'
import ModelIcon from '@/components/common/ModelIcon.vue'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import Icon from '@/components/icons/Icon.vue'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import {
  BILLING_MODE_IMAGE,
  BILLING_MODE_TOKEN,
  BILLING_MODE_VIDEO,
  REASONING_EFFORT_LEVELS,
} from '@/constants/channel'
import type { GroupPlatform } from '@/types'
import { useClipboard } from '@/composables/useClipboard'
import {
  buildTimePricingDisplayRows,
  formatBillingMode,
  formatCompactRequestPrice,
  formatCompactTokenPrice,
  formatRateMultiplier,
  formatTimePricingTokenPrice,
  getActiveTimePricingMultiplier,
  hasEnabledTimePricing,
  resolveAvailableGroupPriceMultiplier,
  type TimePricingDisplayRow,
  type AvailableChannelPricingLabels,
} from '@/utils/availableChannelsCatalog'
import type { AvailableModelMarketplaceCard } from '@/utils/availableModelMarketplace'
import { platformLabel } from '@/utils/platformColors'

const props = defineProps<{
  cards: AvailableModelMarketplaceCard[]
  loading: boolean
  pricingLabels: AvailableChannelPricingLabels
  emptyLabel: string
  userGroupRates: Record<number, number>
  applyRateMultiplier?: boolean
  showGroupRates?: boolean
  runtimeMetrics?: Record<string, ModelRuntimeMetrics>
}>()

const { t } = useI18n()
const { copyToClipboard } = useClipboard()

const RATE_COMPARISON_EPSILON = 1e-9

interface TokenPriceRow {
  key: string
  label: string
  value: number | null
}

function hasImageTokenPrices(pricing: UserSupportedModelPricing): boolean {
  // Zero-filled image fields alone must not reclassify an ordinary token model.
  return pricing.billing_mode === BILLING_MODE_TOKEN
    && ((pricing.image_input_price ?? 0) > 0 || (pricing.image_output_price ?? 0) > 0)
}

function tokenHeadlinePriceRows(card: AvailableModelMarketplaceCard): TokenPriceRow[] {
  const pricing = card.pricingOptions[0]
  if (!pricing) return []
  const hasImagePrices = hasImageTokenPrices(pricing)
  // Billing falls back to text input for zero image input; image output can be explicitly free.
  const imageInput = hasImagePrices && (pricing.image_input_price ?? 0) > 0
  const imageOutput = hasImagePrices && pricing.image_output_price != null
  return [
    {
      key: imageInput ? 'image-input' : 'input',
      label: t(imageInput ? 'availableChannels.pricing.imageInputPrice'
        : hasImagePrices ? 'availableChannels.modelMarketplace.reference.textInput' : 'availableChannels.pricing.inputPrice'),
      value: (imageInput ? pricing.image_input_price : pricing.input_price) ?? null,
    },
    {
      key: imageOutput ? 'image-output' : 'output',
      label: t(imageOutput ? 'availableChannels.pricing.imageOutputPrice'
        : hasImagePrices ? 'availableChannels.modelMarketplace.reference.textOutput' : 'availableChannels.pricing.outputPrice'),
      value: (imageOutput ? pricing.image_output_price : pricing.output_price) ?? null,
    },
  ]
}

function tokenDetailPriceRows(card: AvailableModelMarketplaceCard): TokenPriceRow[] {
  const pricing = card.pricingOptions[0]
  if (card.pricingOptions.length !== 1 || pricing?.billing_mode !== BILLING_MODE_TOKEN) return []
  const headlineKeys = new Set(tokenHeadlinePriceRows(card).map(row => row.key))
  const rows: TokenPriceRow[] = [
    { key: 'input', label: t('availableChannels.modelMarketplace.reference.textInput'), value: pricing.input_price },
    { key: 'output', label: t('availableChannels.modelMarketplace.reference.textOutput'), value: pricing.output_price },
    { key: 'image-input', label: t('availableChannels.pricing.imageInputPrice'), value: pricing.image_input_price },
    { key: 'image-output', label: t('availableChannels.pricing.imageOutputPrice'), value: pricing.image_output_price },
    { key: 'cache-read', label: t('availableChannels.modelMarketplace.reference.cacheRead'), value: pricing.cache_read_price },
    { key: 'cache-write', label: t('availableChannels.modelMarketplace.reference.cacheWrite'), value: pricing.cache_write_price },
    { key: 'cache-write-1h', label: t('availableChannels.modelMarketplace.timePricing.cacheWrite1h'), value: pricing.cache_write_1h_price ?? null },
  ]
  return rows
    .filter(row => !headlineKeys.has(row.key))
    .map(row => ({ ...row, value: displayPrice(card, row.value ?? null, pricing) }))
    .filter(row => row.value != null && row.value > 0)
}

// One clock per marketplace; only minute changes invalidate price calculations.
const { now, pause, resume } = useNow({ interval: 1000, controls: true })
const visibility = useDocumentVisibility()
const hasScheduledPrices = computed(() => props.cards.some(card => card.pricingOptions.some(hasEnabledTimePricing)))
const pricingMinute = computed(() => Math.floor(now.value.getTime() / 60_000))
const pricingTime = computed(() => new Date(pricingMinute.value * 60_000))

watch([hasScheduledPrices, visibility], ([enabled, state]) => {
  if (enabled && state === 'visible') {
    // Background tabs may have missed ticks; refresh before resuming the timer.
    now.value = new Date()
    resume()
  } else {
    pause()
  }
}, { immediate: true })

interface AvailableModelGroupSection {
  group: UserAvailableGroup
  cards: AvailableModelMarketplaceCard[]
}

interface GroupRateBadge {
  kind: 'group' | 'user' | 'image' | 'video'
  value: number
}

const groupSections = computed(() => {
  const sections = new Map<number, AvailableModelGroupSection>()
  props.cards.forEach((card) => {
    const section = sections.get(card.group.id) ?? { group: card.group, cards: [] }
    section.cards.push(card)
    sections.set(card.group.id, section)
  })
  return Array.from(sections.values(), section => ({
    ...section,
    rates: props.showGroupRates && props.applyRateMultiplier ? groupRateBadges(section) : [],
  }))
})

function groupRateBadges(section: AvailableModelGroupSection): GroupRateBadge[] {
  const { group } = section
  const prices = section.cards.flatMap(card => card.pricingOptions)
  const hasIndependentImages = group.image_rate_independent && prices.some(price => price?.billing_mode === BILLING_MODE_IMAGE)
  const hasIndependentVideos = group.video_rate_independent && prices.some(price => price?.billing_mode === BILLING_MODE_VIDEO)
  const hasOrdinaryPrices = prices.some(price => (
    !(price?.billing_mode === BILLING_MODE_IMAGE && hasIndependentImages)
    && !(price?.billing_mode === BILLING_MODE_VIDEO && hasIndependentVideos)
  ))
  const rates: GroupRateBadge[] = []
  // A mixed group can publish ordinary, independently billed image, and independently billed video models.
  if (hasOrdinaryPrices) {
    const userRate = props.userGroupRates[group.id]
    rates.push({
      kind: userRate != null && userRate !== (group.rate_multiplier ?? 1) ? 'user' : 'group',
      value: resolveAvailableGroupPriceMultiplier(group, props.userGroupRates),
    })
  }
  if (hasIndependentImages) {
    rates.push({ kind: 'image', value: resolveAvailableGroupPriceMultiplier(group, props.userGroupRates, BILLING_MODE_IMAGE) })
  }
  if (hasIndependentVideos) {
    rates.push({ kind: 'video', value: resolveAvailableGroupPriceMultiplier(group, props.userGroupRates, BILLING_MODE_VIDEO) })
  }
  return rates
}

function pricingUnit(pricing: UserSupportedModelPricing): string {
  return pricing.billing_mode === BILLING_MODE_TOKEN
    ? props.pricingLabels.unitPerMillion
    : props.pricingLabels.unitPerRequest
}

function requestPrice(card: AvailableModelMarketplaceCard, pricing: UserSupportedModelPricing): string {
  const value = pricing.per_request_price
  return `${formatCompactRequestPrice(displayPrice(card, value, pricing))} ${props.pricingLabels.unitPerRequest}`
}

function reasoningEffortMultipliers(pricing: UserSupportedModelPricing | null): Array<[string, string]> {
  const multipliers = pricing?.reasoning_effort_multipliers
  if (!multipliers) return []
  return REASONING_EFFORT_LEVELS.flatMap((effort) => {
    const multiplier = multipliers[effort]
    return typeof multiplier === 'number' && Number.isFinite(multiplier) && multiplier > 0
      ? [[effort, Number(multiplier.toFixed(4)).toString()] as [string, string]]
      : []
  })
}

function displayPrice(
  card: AvailableModelMarketplaceCard,
  value: number | null,
  pricing: UserSupportedModelPricing | null = card.pricingOptions[0] ?? null,
): number | null {
  return value == null ? null : value * effectiveDisplayMultiplier(card, pricing)
}

function priceMultiplier(
  card: AvailableModelMarketplaceCard,
  pricing: UserSupportedModelPricing | null = card.pricingOptions[0] ?? null,
): number {
  if (!props.applyRateMultiplier) return 1
  return resolveAvailableGroupPriceMultiplier(
    card.group,
    props.userGroupRates,
    pricing?.billing_mode,
  )
}

function effectiveDisplayMultiplier(
  card: AvailableModelMarketplaceCard,
  pricing: UserSupportedModelPricing | null = card.pricingOptions[0] ?? null,
): number {
  if (hasTimePricing(pricing)) {
    return activeTimePricingMultiplier(pricing)
  }
  return priceMultiplier(card, pricing)
}

function hasAdjustedPrice(
  card: AvailableModelMarketplaceCard,
  pricing: UserSupportedModelPricing | null = card.pricingOptions[0] ?? null,
): boolean {
  return Math.abs(effectiveDisplayMultiplier(card, pricing) - 1) > RATE_COMPARISON_EPSILON
}

function showOriginalPrice(
  card: AvailableModelMarketplaceCard,
  value: number | null,
  pricing: UserSupportedModelPricing | null = card.pricingOptions[0] ?? null,
): boolean {
  return value != null && hasAdjustedPrice(card, pricing)
}

function isDiscountedPrice(
  card: AvailableModelMarketplaceCard,
  pricing: UserSupportedModelPricing | null = card.pricingOptions[0] ?? null,
): boolean {
  return hasAdjustedPrice(card, pricing) && effectiveDisplayMultiplier(card, pricing) < 1
}

function discountPercent(
  card: AvailableModelMarketplaceCard,
  pricing: UserSupportedModelPricing | null = card.pricingOptions[0] ?? null,
): string {
  const percentage = Math.max(0, (1 - effectiveDisplayMultiplier(card, pricing)) * 100)
  return Number(percentage.toFixed(2)).toString()
}

function hasTimePricing(pricing: UserSupportedModelPricing | null): boolean {
  return hasEnabledTimePricing(pricing)
}

function activeTimePricingMultiplier(pricing: UserSupportedModelPricing | null): number {
  return getActiveTimePricingMultiplier(pricing, pricingTime.value)
}

function timePricingRows(
  _card: AvailableModelMarketplaceCard,
  pricing: UserSupportedModelPricing,
): TimePricingDisplayRow[] {
  return buildTimePricingDisplayRows(
    pricing,
    {
      otherTimes: t('availableChannels.modelMarketplace.timePricing.otherTimes'),
      unnamedType: t('availableChannels.modelMarketplace.timePricing.unnamedType'),
    },
    pricingTime.value,
  )
}

function scalePricing(
  pricing: UserSupportedModelPricing,
  multiplier: number,
): UserSupportedModelPricing {
  const scale = (value: number | null) => (value == null ? null : value * multiplier)
  return {
    ...pricing,
    input_price: scale(pricing.input_price),
    output_price: scale(pricing.output_price),
    cache_write_price: scale(pricing.cache_write_price),
    cache_write_1h_price: scale(pricing.cache_write_1h_price ?? null),
    cache_read_price: scale(pricing.cache_read_price),
    image_input_price: scale(pricing.image_input_price),
    image_output_price: scale(pricing.image_output_price),
    per_request_price: scale(pricing.per_request_price),
    intervals: pricing.intervals.map((interval) => ({
      ...interval,
      input_price: scale(interval.input_price),
      output_price: scale(interval.output_price),
      cache_write_price: scale(interval.cache_write_price),
      cache_write_1h_price: scale(interval.cache_write_1h_price ?? null),
      cache_read_price: scale(interval.cache_read_price),
      per_request_price: scale(interval.per_request_price),
    })),
  }
}

function endpointLabel(protocol: UserSupportedEndpoint['protocol']): string {
  switch (protocol) {
    case 'anthropic_messages':
      return 'Messages'
    case 'openai_chat_completions':
      return 'Chat'
    case 'openai_responses':
      return 'Responses'
  }
}

function copyModel(name: string) {
  void copyToClipboard(name, t('availableChannels.modelMarketplace.modelCopied'))
}

function copyEndpoint(path: string) {
  void copyToClipboard(path, t('availableChannels.endpoints.copied'))
}
</script>

<style scoped>
.model-card-grid {
  display: grid;
  /* Keep sparse groups aligned with full rows instead of stretching their cards. */
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 20rem), 1fr));
  gap: 1rem;
}
</style>
