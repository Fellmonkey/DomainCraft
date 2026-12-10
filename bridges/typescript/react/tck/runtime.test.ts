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

import { consumeOAuthTokenFromUrl, useForgotPassword, useLogin, useMe } from "./generated/src/generated/auth";
import { getToken, setToken } from "./generated/src/generated/client";
import { productKeys, useUpdateProduct } from "./generated/src/generated/hooks";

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
});
