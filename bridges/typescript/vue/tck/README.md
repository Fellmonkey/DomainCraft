# vue-rest runtime TCK

Hand-written oracle for the **runtime behavior** of generated vue-rest
composables — the half the glue `tsc --noEmit` smoke cannot certify:

- `useLogin` stores the returned JWT via the client's token holder;
- `useMe` clears a stale token when the server answers 401;
- `useForgotPassword` resolves on the anti-enumeration 202 contract;
- `useUpdateProduct` rolls optimistic cache writes back on server error.

`tck.sh` generates `./generated` from `compliance-suite/kitchen-sink.yaml`
before running `npm run certify` here. Fetch is stubbed at the global
boundary, so the real generated client (ApiError taxonomy, headers, retry
policy) executes unmocked. Semantics mirror the react-rest runtime TCK —
the two framework layers must behave identically over the shared contract.
