Create a **new** Antigravity Starter Tier cloud app for the Mynah relay demo.
Use the Antigravity / AI Studio **Publish** flow. I will review and click Publish.
Use `mynah-demo` as the subdomain, or `mynah-live` if unavailable (6–63 characters).
If both are taken, ask me for a different new name. Leave `honwee.cloud.run`
and `lumist-beam.cloud.run` untouched. Never select an existing app to update,
replace or delete.

- Use the free Starter Tier in `asia-east1` with minimum **0** instances and
  maximum **1**. Allow concurrent requests on that instance so a worker,
  browser sockets and health probes can coexist. No billing, paid resources,
  upgrades or direct `gcloud` deployment. If the free publish flow cannot
  meet these constraints, stop and tell me which setting is unavailable.
- Use only the supplied `deploy/colab-relay/relay_server.py` and
  `deploy/colab-relay/index.html`. Place them together in the app root.
  Use Python 3.10+ with the standard library. Start one server process with
  `python3 relay_server.py`. Do not install packages, bundle the repository,
  run the GPU worker, or include the notebook or model files.
- Serve HTTP on the single platform port (`0.0.0.0`, `PORT` injected at runtime,
  default 8080). Preserve WebSocket upgrades at `/browser` and `/worker` and
  pass text and binary messages unchanged. Use platform HTTPS/WSS termination.
  Allow a 60-minute request timeout if the free publish controls offer it.
  Report the effective timeout if shown. Use `GET /health` for the HTTP health
  check, even without a worker.
- Let me set `RELAY_TOKEN` and `ADAPTION_API_KEY` privately as server runtime
  environment variables before publication. The relay needs `RELAY_TOKEN` and
  the latter variable is reserved for the full backend. Never request their
  values in chat, print them, log request headers or WebSocket payloads,
  place values in source, build arguments, URLs or client code, or generate
  an environment file.
- Show me the new app name, tier, region and scaling settings for review.
  After I publish, report the new HTTPS URL. Verify that `GET /health` returns
  200, `/status` reports worker presence and `/` displays the relay page.
  A disconnected worker is expected until I start it in Colab. Report any
  checks you could not perform.
