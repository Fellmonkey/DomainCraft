/* Hand-written runtime oracle for vue-rest generated composables, against
 * the kitchen-sink.yaml generation (tck.sh renders ./generated first).
 * Mirrors the react-rest runtime TCK: token lifecycle in auth composables
 * and optimistic cache rollback in entity mutations. Fetch is stubbed at
 * the global boundary, so the real generated client executes unmocked. */
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { mount } from "@vue/test-utils";
import { defineComponent } from "vue";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { useForgotPassword, useLogin, useMe } from "./generated/src/generated/auth";
import { getToken, setToken } from "./generated/src/generated/client";
import { productKeys, useUpdateProduct } from "./generated/src/generated/composables";

type FetchCall = { url: string; init: RequestInit | undefined };

let fetchCalls: FetchCall[] = [];
let handler: (call: FetchCall) => Response;

function jsonResponse(status: number, body: unknown): Response {
  const text = typeof body === "string" ? body : JSON.stringify(body);
  return {
    ok: status >= 200 && status < 300,
    status,
    headers: { get: (_name: string) => null },
    text: async () => text,
    json: async () => body,
  } as unknown as Response;
}

function stubFetch(impl: (call: FetchCall) => Response): void {
  handler = impl;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: unknown, init?: RequestInit) => {
      const call: FetchCall = { url: String(url), init };
      fetchCalls.push(call);
      return handler(call);
    }),
  );
}

const mountedWrappers: { unmount: () => void }[] = [];

// Runs a composable inside a mounted component with Vue Query installed,
// capturing its return value (the vue equivalent of renderHook). The
// component stays mounted until afterEach: unmounting before an async
// query settles can cancel it and leave the result pending forever.
function runComposable<T>(factory: () => T, queryClient: QueryClient): T {
  let captured: T | undefined;
  const wrapper = mount(
    defineComponent({
      setup() {
        captured = factory();
        return () => null;
      },
    }),
    { global: { plugins: [[VueQueryPlugin, { queryClient }]] } },
  );
  mountedWrappers.push(wrapper);
  if (captured === undefined) throw new Error("composable was not captured");
  return captured;
}

function makeClient(): QueryClient {
  return new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
}

async function flush(): Promise<void> {
  await new Promise((resolve) => setTimeout(resolve, 0));
  await new Promise((resolve) => setTimeout(resolve, 0));
}

beforeEach(() => {
  fetchCalls = [];
  setToken(null);
  localStorage.clear();
});

afterEach(() => {
  while (mountedWrappers.length > 0) mountedWrappers.pop()?.unmount();
  vi.unstubAllGlobals();
});

describe("auth composables", () => {
  it("useLogin stores the returned token", async () => {
    stubFetch(() => jsonResponse(200, { token: "tok-vue-1" }));
    const login = runComposable(() => useLogin(), makeClient());

    await login.mutateAsync({ email: "user@test.com", password: "Secret123!" });

    expect(getToken()).toBe("tok-vue-1");
    expect(fetchCalls).toHaveLength(1);
    expect(fetchCalls[0].url).toContain("/api/user/login");
    expect(fetchCalls[0].init?.method).toBe("POST");
  });

  it("useMe clears a stale token on 401", async () => {
    setToken("stale-token");
    stubFetch(() => jsonResponse(401, { message: "unauthorized" }));
    const me = runComposable(() => useMe(), makeClient());

    await vi.waitFor(() => expect(me.isError.value).toBe(true), { timeout: 10_000 });
    expect(getToken()).toBeNull();
  });

  it("useForgotPassword resolves on the anti-enumeration 202", async () => {
    stubFetch(() => jsonResponse(202, { message: "If an account exists for that email, a reset link has been sent" }));
    const forgot = runComposable(() => useForgotPassword(), makeClient());

    await forgot.mutateAsync({ email: "user@test.com" });

    expect(fetchCalls[0].url).toContain("/api/user/forgot-password");
  });
});

describe("optimistic mutations", () => {
  it("useUpdateProduct rolls the cache back when the server rejects", async () => {
    const id = "11111111-1111-1111-1111-111111111111";
    const original = { id, name: "Original" };
    const queryClient = makeClient();
    queryClient.setQueryData(productKeys.detail(id), original);
    queryClient.setQueryData(productKeys.list(), {
      items: [original],
      totalCount: 1,
      totalPages: 1,
      page: 1,
      pageSize: 20,
    });

    stubFetch(() => jsonResponse(500, { message: "boom" }));
    const update = runComposable(() => useUpdateProduct(id), queryClient);

    await update.mutateAsync({ name: "Changed" } as never).catch(() => undefined);
    await flush();

    const detail = queryClient.getQueryData<{ name: string }>(productKeys.detail(id));
    expect(detail?.name).toBe("Original");
    const list = queryClient.getQueryData<{ items: { name: string }[] }>(productKeys.list());
    expect(list?.items[0]?.name).toBe("Original");
  });
});
