# Regression benchmark

Command: `npm run benchmark` (= `go -C backend run ./cmd/benchmark`). Flags: `-patients a,b`, `-backend-dir DIR` (build and run another checkout), `-update-baseline`, `-reingest-force`, `-env-file`, `-out`.
Runtime about 17 min for the whole corpus (local OCR, about 2 min per patient for analyze, plus re-ingest).

## What it does
1. Loads `backend/testinfra/test.env` itself (never the repo `.env`), forces `POSTGRES_DB=refratia_bench`, `BUCKET_NAME=refratia-bench`, `REFRATIA_NO_DOTENV=1`, `OPENAI_API_KEY=""`, and refuses to run unless the endpoints are the isolated testinfra (127.0.0.1:55432 / :53900). The backend subprocess gets only that env plus PATH/HOME, not the caller's environment.
2. Takes a lock (`$TMPDIR/refratia-benchmark.lock`): only one run at a time, because the bench DB and bucket are shared and wiped at start.
3. Drops/recreates `refratia_bench`, empties the bucket, builds the backend, starts it on a free port, waits for `/health`, kills it on exit.
4. Per folder: `/api/intakes/inspect` (what the UI prefills; files it cannot recognize get the ground-truth classification, as a human would choose, and are labeled `human-assisted`), then ONE `/api/intakes/analyze?stream=1` with all files, `classifications` and `processFiles`, like `useIntakeWorkflow.ts`.
5. Scores every ground-truth field (`status valid` and `verification agent_visual`) through the app paths in `field_spec.json` (extractionfields). Outcomes: `pass`, `incorrect`, `missing`, `conflicting` (only from `extraction_diagnostics`), `unexpected_value` (the app has a value where ground truth is missing/not_applicable), `not_in_app` (spec has no app path; not scored), `unverified` (needs_human; never a pass).
   Numbers are compared after rounding to the printed decimals (coma magnitude: abs 0.001); strings after trim/case/accent folding. Coma Z31 strings like "0.097 µm @ 151°" are parsed. Stage comes from `analysis.extraction_diagnostics` (C4) when present, else it is inferred and labeled `inferred`.
6. Identity: name, birth date (not scored when ground truth is needs_human), no age 0 / no age without a birth date, and the `data_nascimento_invertida` warning anywhere in the analysis when ground truth requires it (francisco).
7. Persistence after `confirm`: exactly 1 new `patients` row (name/birth checked); new `exams` rows == `expected_exam_records.count`; each row's (exam_type, eye, source file) matches (source derived from the sha256 prefix or original name in `object_key`/`filename`; when not derivable the match is on type+eye and says so); `patient_id` and `case_id` relations; every row's object exists in Garage with the same size; `paciente_compilado.json` marker exists. Then confirm again (same intakeId) and re-ingest (analyze + confirm again, checkpoints reused unless `-reingest-force`): no patient/row/object added or removed. Size-only changes (the merged manifest) are recorded, not failed.
8. Output: `backend/benchmark/out/<timestamp>/{report.md,report.json,raw/,backend.log}` (gitignored; raw responses and logs contain patient data, keep local).

## Timing profile (opt-in)
```
npm run benchmark -- -profile -compare backend/benchmark/out/<reference>/report.json
```
Runs the normal benchmark (same scoring, same exit codes) with the backend's `REFRATIA_PROFILE` set, and writes to the run directory:
- `timings.jsonl`: one span per line (`ts_us`, `dur_us`, `src` server|bench, `run`, `req`, `kind`, `label`, `doc`, `stage`, `outcome`, `attrs`). Requests are labelled `p<n>/<step>` (n = position in the patient list; steps inspect, analyze, confirm1, confirm2, reingest, confirm3) and documents by upload index. No names, filenames, OCR text, values or error messages.
- `profile.md` / `profile.json`: startup (exec to healthy, DB open, migrations, per-engine Tesseract init), per-request client vs server time and handler phases, per-document breakdown, per-stage calls / summed / covered wall / child CPU / first vs median call, OCR call sites (which parser helper asked, so retries show up as call counts), a per-request "what was in flight" split (OCR only, OCR plus other work, Go preprocessing only, rendering without OCR, other, idle; OCR-active time, time with exactly one OCR call, average OCR concurrency), and a call-site table for fresh analyzes (calls, summed, covered wall, and "only in flight" = time that site was the sole call running, i.e. what directly delayed the request).
- The re-ingest stage table is titled WARM REPEAT when no re-ingest document reused a checkpoint (`reused=false` on every `doc` span): it then measures a second full extraction in the same process, not checkpoint reuse.

Stages: `pdf.inspect`, `pdf.render`, `proc.pdfinfo|pdftotext|pdftoppm|tesseract` (subprocesses, with child CPU; `site=retinography` is the parser that bypasses the shared OCR code), `ocr.recognize` (attrs `backend`, `psm`, `wait_ms` = engine-pool wait), `ocr.engine_init`, `preprocess.*`, `parse.*`, `validate.*`, `checkpoint.*`, `garage.*`, `sql.*` (every gorm statement), `sql.transaction` (confirm BEGIN..COMMIT), `parallel.map` (fork to join), `analyze.*` / `confirm.*` (sequential handler phases), `startup.*`, and `startup.info` (OCR backend actually built, Tesseract version, GOMAXPROCS, OMP_THREAD_LIMIT).

Read "covered wall" as the most that removing a stage could save; "summed" larger than "covered" means the calls ran in parallel. Never add stages together. `-profile-summary <timings.jsonl>` re-summarizes an existing file offline. Off by default: without `REFRATIA_PROFILE` every span is a nil no-op. The server can also be profiled outside the benchmark by setting `REFRATIA_PROFILE=/path/timings.jsonl`.

## Pass/fail
Exit 1 on: a regression (field in `backend/benchmark/last_pass.json` that no longer passes, for the patients that were run), any failed persistence/identity/idempotency check, or any failing field with role decisive, cross_check or identity. `-update-baseline` rewrites `last_pass.json` (merging patients that were not run). Classification checks are informational.

## Not done
Overlay/crop rendering (needs `extraction_diagnostics` page+bbox from the OCR agent, not emitted yet). `not_in_app` fields (e.g. 4 mm coma, `iol_calculation.measurement_date`) are listed but not scored until the app gets a path.

## Expected rejections (`groundtruth/_eligibility.json`)
A corpus folder the app must reject (e.g. no optical biometry, required since c63d800) is listed with `expected_http` and `reason_contains`. The harness checks that exact rejection (`eligibility/expected_rejection`); the folder is then not field-scored, not compared with `last_pass.json` (its entries are kept), and is listed under "Ineligible patients". If the app stops rejecting it, the check fails the run and the folder is scored normally. Its ground truth file is unchanged. The handler-level guard is `TestAnalyzeRejectsIntakeWithoutOpticalBiometry`.

## Out-of-protocol documents
Fields on exam types whose protocol is `out_of_protocol` in `backend/src/shared/examtype` (e.g. `anterior_segment_photo`, `corneal_topography_other`) are still extracted, persisted and scored, but are always optional (role `optional_out_of_protocol`): they never count as required failures or block a run. Product decision, 2026-11-13.

## Reference state
Engineering reference: `cac8a1b` (gate `out/20261113-150559`, scorer `048e9b6`); `last_pass.json` = its 509 passing fields. Known non-passing fields that stay in the benchmark (regressions vs option A, unresolved required fields, the one wrong informative value) are listed in `final-report.md`.
