// Protocol v1 lives in the canonical SDK source; SealChat's host imports it
// from there so the served SDK and the host cannot drift.
export * from '../../../tools/channel-app/packages/sdk/src/protocol'
