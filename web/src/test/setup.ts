import '@testing-library/jest-dom/vitest'

// jsdom has no layout engine: every element measures 0x0. Recharts'
// ResponsiveContainer reads its own clientWidth and clientHeight to size
// the chart, and warns (and renders nothing) when they come back 0. Give
// only that element a fixed, non-zero size, so charts render at a stable
// size in tests; everything else (e.g. the legend's wrapper, which also
// measures itself, to decide how much it should shrink the plot area)
// keeps jsdom's real — zero — measurement. Also stub ResizeObserver, unused
// by jsdom but required by Recharts and some Radix primitives, as a no-op:
// the container size above is read directly on mount, without waiting for a
// resize notification.
class ResizeObserverMock {
  observe(): void {}
  unobserve(): void {}
  disconnect(): void {}
}

Object.defineProperty(globalThis, 'ResizeObserver', {
  writable: true,
  configurable: true,
  value: ResizeObserverMock,
})

for (const [property, size] of [
  ['clientWidth', 500],
  ['clientHeight', 300],
] as const) {
  const real = Object.getOwnPropertyDescriptor(Element.prototype, property)!.get!
  Object.defineProperty(Element.prototype, property, {
    configurable: true,
    get(this: Element): number {
      return this.classList.contains('recharts-responsive-container') ? size : real.call(this)
    },
  })
}

// jsdom has no matchMedia either. Answer width queries against
// window.innerWidth (a test can set it to play a phone or a desktop) and
// everything else (hover, color scheme) with false.
function matches(query: string): boolean {
  const width = window.innerWidth
  const min = /min-width:\s*(\d+)px/.exec(query)
  const max = /max-width:\s*(\d+)px/.exec(query)
  if (!min && !max) return false
  return (!min || width >= Number(min[1])) && (!max || width <= Number(max[1]))
}

Object.defineProperty(window, 'matchMedia', {
  writable: true,
  configurable: true,
  value: (query: string): MediaQueryList =>
    ({
      media: query,
      get matches() {
        return matches(query)
      },
      onchange: null,
      addEventListener() {},
      removeEventListener() {},
      addListener() {},
      removeListener() {},
      dispatchEvent: () => false,
    }) as MediaQueryList,
})

// No server answers the widget stream under jsdom: every test that does
// not open one itself (widget-stream.test.ts does) sees it fail at once,
// so each widget falls back to the GET the test mocks.
import { endpoints } from '@/lib/api'
endpoints.widgetStream = () => Promise.reject(new TypeError('no widget stream in tests'))

// The sidebar polls the inbox's active count: a test that renders it
// without mocking listNotifications itself (App.test.tsx stubs fetch for
// other routes) sees an empty inbox, not a stray request.
endpoints.listNotifications = () => Promise.resolve({ notifications: [], active: 0 })
