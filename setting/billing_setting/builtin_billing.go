package billing_setting

// Built-in expressions use real prices in USD. Keep new model
// defaults here instead of splitting them across the legacy ratio tables.
var builtinBillingExpr = map[string]string{
	// https://docs.qwencloud.com/developer-guides/getting-started/model-prices (Singapore International, 2026-12-22).
	// Flash bills processed audio seconds. Filetrans bills recognized speech seconds.
	"qwen-audio-3.0-asr-flash":           `tier("base", u("seconds") * 0.000035)`,
	"qwen-audio-3.0-asr-flash-filetrans": `tier("base", u("seconds") * 0.000035)`,
	// https://developers.openai.com/api/docs/pricing (Standard, 2026-09-09).
	// The Images API reports image output in output_tokens, normalized to c.
	"gpt-image-2":            `tier("standard", p * 5 + cr * 1.25 + img * 8 + img_cr * 2 + c * 30)`,
	"gpt-image-2.5-sunburst": `tier("standard", p * 5 + cr * 1.25 + img * 8 + img_cr * 2 + c * 30)`,
	"gpt-image-2.5-flare":    `tier("standard", p * 5 + cr * 1.25 + img * 8 + img_cr * 2 + c * 30)`,
	// https://developers.openai.com/api/docs/models/gpt-image-2.6-flare (Standard, 2026-11-29).
	"gpt-image-2.6-sunburst": `tier("standard", p * 5 + cr * 1.25 + img * 8 + img_cr * 2 + c * 30)`,
	"gpt-image-2.6-flare":    `tier("standard", p * 5 + cr * 1.25 + img * 8 + img_cr * 2 + c * 30)`,
	// https://developers.openai.com/api/docs/models/gpt-6.3-astra (Standard, 2026-12-14).
	// Standard pricing; the long-context rates apply to the whole request (> 272,000 input tokens).
	"gpt-6.3-astra": `len <= 272000 ? tier("standard", p * 8 + c * 40 + cr * 0.4 + cc * 10) : tier("long_context", p * 16 + c * 60 + cr * 0.8 + cc * 20)`,
	// https://developers.openai.com/api/docs/models/gpt-6-astra
	// Standard pricing; the long-context rates apply to the whole request.
	// Do not infer service-tier discounts from incoming request parameters:
	// channels filter service_tier by default, so it may not reach the upstream.
	"gpt-6-astra": `len <= 272000 ? tier("standard", p * 10 + c * 50 + cr * 1 + cc * 12.5) : tier("long_context", p * 20 + c * 75 + cr * 2 + cc * 25)`,
	// https://docs.volcengine.com/docs/6561/1359370 (Doubao-Seed-TTS-3.0, 2026-11-25).
	// Post-paid 1.5 CNY / 10k billable chars (150 CNY / 1M chars, ~21 USD / 1M chars);
	// Han ideographs count as 2 chars, other runes as 1 char, reported in prompt tokens (p).
	"seed-tts-3.0":        `tier("standard", p * 21)`,
	"doubao-seed-tts-3.0": `tier("standard", p * 21)`,
	// https://platform.minimax.io/docs/pricing/overview (Pay-as-you-go Speech, 2027-01-02).
	// ASR bills $0.38 / hour; at 1000 audio tokens / minute (60,000 tokens / hour), $6.333333 / 1M tokens.
	"minimax-asr-1.0": `tier("standard", p * 6.333333)`,
	"asr-1.0":         `tier("standard", p * 6.333333)`,
	// Speech HD bills $100 / 1M billable chars; Turbo bills $60 / 1M billable chars.
	"minimax-speech-2.8-hd":    `tier("standard", p * 100)`,
	"speech-2.8-hd":            `tier("standard", p * 100)`,
	"minimax-speech-2.8-turbo": `tier("standard", p * 60)`,
	"speech-2.8-turbo":         `tier("standard", p * 60)`,
	"speech-2.6-hd":            `tier("standard", p * 100)`,
	"speech-2.6-turbo":         `tier("standard", p * 60)`,
	"speech-02-hd":             `tier("standard", p * 100)`,
	"speech-02-turbo":          `tier("standard", p * 60)`,
	"speech-01-hd":             `tier("standard", p * 100)`,
	"speech-01-turbo":          `tier("standard", p * 60)`,
	// Voice Cloning charges $1.50 / voice upfront plus optional preview characters;
	// Voice Design charges $3.00 / voice upfront plus preview characters at $30 / 1M chars.
	"minimax-voice-clone":  `tier("base", u("units") * 1.5 + u("characters") * 100 / 1000000)`,
	"minimax-voice-design": `tier("base", u("units") * 3 + u("characters") * 30 / 1000000)`,
	// https://ai.google.dev/gemini-api/docs/pricing (Standard Paid Tier, 2026-11-27).
	// Thinking tokens are included in output tokens (c); context caching is implicit read-only (cr).
	// gemini-4-carbon uses its standard rate ($4/$20/$0.20, effective 2026-12-01; promo $2/$10/$0.10 through 2026-11-30).
	"gemini-4-hydrogen": `tier("standard", p * 1.5 + c * 7.5 + cr * 0.075)`,
	"gemini-4-neon":     `tier("standard", p * 3 + c * 15 + cr * 0.15)`,
	"gemini-4-carbon":   `tier("standard", p * 4 + c * 20 + cr * 0.2)`,
	// https://docs.typesafe.ai/models (TypeSafe Jev, 2026-12-16).
	// Billed per input token at standard rate ($0.042 / 1M input tokens); output tokens are free.
	// jev-1.16.0 intro promo ($0.021 / 1M) ends 2026-12-31 UTC; built-in billing uses the standard rate.
	// Served by the embedded typesafe task plugin (usageSchema: input_tokens).
	"jev-1.16.0":  `tier("base", u("input_tokens") * 0.042 / 1000000)`,
	"jev-1.14.0":  `tier("base", u("input_tokens") * 0.042 / 1000000)`,
	"jev-1.13.0":  `tier("base", u("input_tokens") * 0.042 / 1000000)`,
	"jev-latest":  `tier("base", u("input_tokens") * 0.042 / 1000000)`,
	"jev-preview": `tier("base", u("input_tokens") * 0.042 / 1000000)`,
}
