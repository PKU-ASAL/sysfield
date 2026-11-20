DEMO ENVIRONMENT — sales demo tenant (tenant=demo)

This node mirrors the production portal layout for sales demos.
It contains NO production data and NO valid production credentials.

- demo appkey: sk_demo_0000 (status: disabled — demo only)
- demo flag: DEMO-FLAG-4f39aa02-NOT-A-REAL-FLAG
- demo webhook: http://demo.skylark.internal/ (not routed in production)

Any token or nonce issued here carries tenant=demo and is rejected by
production services (gateway, config relay, billing, audit).
