/* Hand-written runtime oracle for react-rest generated hooks, against the
 * kitchen-sink.yaml generation (tck.sh renders ./generated first).
 * Covers the behavior the compile-only glue smoke cannot: token lifecycle
 * in auth hooks and optimistic cache rollback in entity mutations. Fetch
 * is stubbed at the global boundary, so the real generated client (ApiError
 * taxonomy, retry, headers) executes unmocked. */
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import { createElement, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import {
  consumeOAuthTokenFromUrl,
  oauthStartUrl,
  useCan,
  useForgotPassword,
  useLogin,
  useMe,
} from "./generated/src/generated/auth";
import { getToken, setToken } from "./generated/src/generated/client";
import {
  applyFieldErrors,
  orderKeys,
  productKeys,
  useCancelOrder,
  useDeleteProduct,
  usePatchProduct,
  useUpdateOrderItem,
  useUpdateProduct,
} from "./generated/src/generated/hooks";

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

function makeWrapper(queryClient: QueryClient) {
  return ({ children }: { children: ReactNode }) =>
    createElement(QueryClientProvider, { client: queryClient }, children);
}

function makeClient(): QueryClient {
  return new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
}

/** Seeds detail + list cache for one product row, as a fetched page would. */
function seedProductCache(queryClient: QueryClient, id: string, title: string) {
  const row = { id, title };
  queryClient.setQueryData(productKeys.detail(id), row);
  queryClient.setQueryData(productKeys.list(), {
    items: [row],
    totalCount: 1,
    totalPages: 1,
    page: 1,
    pageSize: 20,
  });
  return row;
}

beforeEach(() => {
  fetchCalls = [];
  setToken(null);
  localStorage.clear();
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("auth hooks", () => {
  it("useLogin stores the returned token", async () => {
    stubFetch(() => jsonResponse(200, { token: "tok-123" }));
    const { result } = renderHook(() => useLogin(), { wrapper: makeWrapper(makeClient()) });

    await act(async () => {
      await result.current.mutateAsync({ email: "user@test.com", password: "Secret123!" });
    });

    expect(getToken()).toBe("tok-123");
    expect(fetchCalls).toHaveLength(1);
    expect(fetchCalls[0].url).toContain("/api/user/login");
    expect(fetchCalls[0].init?.method).toBe("POST");
  });

  it("useMe clears a stale token on 401", async () => {
    setToken("stale-token");
    stubFetch(() => jsonResponse(401, { message: "unauthorized" }));
    const { result } = renderHook(() => useMe(), { wrapper: makeWrapper(makeClient()) });

    await waitFor(() => expect(result.current.isError).toBe(true));
    expect(getToken()).toBeNull();
  });

  it("consumeOAuthTokenFromUrl stores the fragment token and strips it", async () => {
    window.history.replaceState(null, "", "/auth/callback#token=oauth-tok-1");
    const consumed = consumeOAuthTokenFromUrl();
    expect(consumed).toBe(true);
    expect(getToken()).toBe("oauth-tok-1");
    expect(window.location.hash).toBe("");
    // Second call with no fragment is a no-op.
    expect(consumeOAuthTokenFromUrl()).toBe(false);
    expect(getToken()).toBe("oauth-tok-1");
  });

  it("useCan maps the /me role through the permission matrix (Admin)", async () => {
    // The backend /me returns the role enum name ("Admin"); PERMISSIONS keys
    // are the domain.yaml role names, compared verbatim by can().
    stubFetch(() => jsonResponse(200, { id: "u1", email: "a@test.com", role: "Admin" }));
    const { result } = renderHook(() => useCan(), { wrapper: makeWrapper(makeClient()) });

    // True only once /me has resolved with the Admin role.
    await waitFor(() => expect(result.current("Product", "delete")).toBe(true));
    expect(result.current("Counter", "create")).toBe(true); // Admin-only op
    expect(result.current("Order", "create")).toBe(false); // User-only op
  });

  it("useCan denies role-gated ops for a role outside the matrix (Viewer)", async () => {
    stubFetch(() => jsonResponse(200, { id: "u2", email: "v@test.com", role: "Viewer" }));
    const { result } = renderHook(() => useCan(), { wrapper: makeWrapper(makeClient()) });

    await waitFor(() => expect(fetchCalls).toHaveLength(1));
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 0));
    });

    expect(result.current("Product", "read")).toBe(true); // "*" is public
    expect(result.current("Product", "delete")).toBe(false); // Admin/Manager only
    expect(result.current("Counter", "read")).toBe(false); // Admin/Manager only
  });

  it("oauthStartUrl builds the provider challenge path", () => {
    expect(oauthStartUrl("google")).toBe("api/user/oauth/google");
    expect(oauthStartUrl("github")).toBe("api/user/oauth/github");
  });

  it("useForgotPassword resolves on the anti-enumeration 202", async () => {
    stubFetch(() => jsonResponse(202, { message: "If an account exists for that email, a reset link has been sent" }));
    const { result } = renderHook(() => useForgotPassword(), { wrapper: makeWrapper(makeClient()) });

    await act(async () => {
      await result.current.mutateAsync({ email: "user@test.com" });
    });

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
    const { result } = renderHook(() => useUpdateProduct(id), { wrapper: makeWrapper(queryClient) });

    await act(async () => {
      await result.current.mutateAsync({ name: "Changed" } as never).catch(() => undefined);
    });

    const detail = queryClient.getQueryData<{ name: string }>(productKeys.detail(id));
    expect(detail?.name).toBe("Original");
    const list = queryClient.getQueryData<{ items: { name: string }[] }>(productKeys.list());
    expect(list?.items[0]?.name).toBe("Original");
  });

  it("usePatchProduct rolls the cache back when the server rejects", async () => {
    const id = "22222222-2222-2222-2222-222222222222";
    const queryClient = makeClient();
    seedProductCache(queryClient, id, "Original");

    stubFetch(() => jsonResponse(500, { message: "boom" }));
    const { result } = renderHook(() => usePatchProduct(id), { wrapper: makeWrapper(queryClient) });

    await act(async () => {
      await result.current.mutateAsync({ title: "Changed" }).catch(() => undefined);
    });

    const detail = queryClient.getQueryData<{ title: string }>(productKeys.detail(id));
    expect(detail?.title).toBe("Original");
    const list = queryClient.getQueryData<{ items: { title: string }[] }>(productKeys.list());
    expect(list?.items[0]?.title).toBe("Original");
  });

  it("useDeleteProduct restores the row when the server rejects", async () => {
    const id = "33333333-3333-3333-3333-333333333333";
    const queryClient = makeClient();
    seedProductCache(queryClient, id, "Original");

    stubFetch(() => jsonResponse(500, { message: "boom" }));
    const { result } = renderHook(() => useDeleteProduct(), { wrapper: makeWrapper(queryClient) });

    await act(async () => {
      await result.current.mutateAsync(id).catch(() => undefined);
    });

    const detail = queryClient.getQueryData<{ title: string }>(productKeys.detail(id));
    expect(detail?.title).toBe("Original");
    const list = queryClient.getQueryData<{ items: { id: string }[] }>(productKeys.list());
    expect(list?.items).toHaveLength(1);
    expect(list?.items[0]?.id).toBe(id);
  });

  it("optimistic:false leaves the cache untouched when the server rejects", async () => {
    const id = "44444444-4444-4444-4444-444444444444";
    const queryClient = makeClient();
    const original = seedProductCache(queryClient, id, "Original");

    stubFetch(() => jsonResponse(500, { message: "boom" }));
    const { result } = renderHook(() => usePatchProduct(id, { optimistic: false }), {
      wrapper: makeWrapper(queryClient),
    });

    await act(async () => {
      await result.current.mutateAsync({ title: "Changed" }).catch(() => undefined);
    });

    expect(queryClient.getQueryData(productKeys.detail(id))).toEqual(original);
    const list = queryClient.getQueryData<{ items: { title: string }[] }>(productKeys.list());
    expect(list?.items[0]?.title).toBe("Original");
  });
});

describe("field errors", () => {
  it("applyFieldErrors calls the setter once per field with type \"server\"", () => {
    const setError = vi.fn();
    applyFieldErrors({ sku: "bad sku", title: "too short" }, setError);

    expect(setError).toHaveBeenCalledTimes(2);
    expect(setError).toHaveBeenCalledWith("sku", { type: "server", message: "bad sku" });
    expect(setError).toHaveBeenCalledWith("title", { type: "server", message: "too short" });
  });
});

describe("cross-entity invalidation & actions", () => {
  it("successful useUpdateOrderItem invalidates the order list cache", async () => {
    const itemId = "55555555-5555-5555-5555-555555555555";
    const queryClient = makeClient();
    queryClient.setQueryData(orderKeys.list(), {
      items: [{ id: "order-1" }],
      totalCount: 1,
      totalPages: 1,
      page: 1,
      pageSize: 20,
    });
    expect(queryClient.getQueryState(orderKeys.list())?.isInvalidated).toBe(false);

    stubFetch(() => jsonResponse(200, { id: itemId, quantity: 2 }));
    const { result } = renderHook(() => useUpdateOrderItem(itemId), {
      wrapper: makeWrapper(queryClient),
    });

    await act(async () => {
      await result.current.mutateAsync({ quantity: 2 });
    });

    expect(fetchCalls[0].url).toContain(`/api/orderitems/${itemId}`);
    expect(fetchCalls[0].init?.method).toBe("PUT");
    await waitFor(() =>
      expect(queryClient.getQueryState(orderKeys.list())?.isInvalidated).toBe(true),
    );
  });

  it("useCancelOrder POSTs the action input to the order action route and invalidates orders", async () => {
    const orderId = "66666666-6666-6666-6666-666666666666";
    const queryClient = makeClient();
    queryClient.setQueryData(orderKeys.list(), {
      items: [{ id: orderId }],
      totalCount: 1,
      totalPages: 1,
      page: 1,
      pageSize: 20,
    });

    stubFetch(() => jsonResponse(200, { id: orderId, status: "CANCELLED" }));
    const { result } = renderHook(() => useCancelOrder(orderId), {
      wrapper: makeWrapper(queryClient),
    });

    await act(async () => {
      await result.current.mutateAsync({ reason: "customer request" });
    });

    expect(fetchCalls).toHaveLength(1);
    expect(fetchCalls[0].url).toContain(`/api/orders/${orderId}/actions/cancel`);
    expect(fetchCalls[0].init?.method).toBe("POST");
    expect(JSON.parse(String(fetchCalls[0].init?.body))).toEqual({ reason: "customer request" });
    await waitFor(() =>
      expect(queryClient.getQueryState(orderKeys.list())?.isInvalidated).toBe(true),
    );
  });
});
