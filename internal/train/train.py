"""Fine-tunes a model with LoRA and saves the merged result as a Hugging Face folder.

Run by joypad, which reads the JSON lines this prints. Every line is one event.
"""
import argparse
import gc
import json
import math
import os
import random
import sys
import time


def say(**event):
    print(json.dumps(event), flush=True)


def fail(message):
    say(event="error", message=message)
    sys.exit(1)


def save_tokenizer(tok, folder):
    """Saves tok so that the GGUF converter can read it too. transformers 5
    writes extra_special_tokens as a list, which the converter's transformers 4
    expects as a mapping; as additional_special_tokens both read them alike."""
    tok.save_pretrained(folder)
    path = os.path.join(folder, "tokenizer_config.json")
    with open(path, encoding="utf-8") as f:
        cfg = json.load(f)
    extra = cfg.get("extra_special_tokens")
    if isinstance(extra, list):
        add = cfg.get("additional_special_tokens") or []
        cfg["additional_special_tokens"] = add + [t for t in extra if t not in add]
        del cfg["extra_special_tokens"]
        with open(path, "w", encoding="utf-8") as f:
            json.dump(cfg, f, indent=2, ensure_ascii=False)


def unexpected(kind, value, tb):
    import traceback
    traceback.print_exception(kind, value, tb, file=sys.stderr)
    if kind.__name__ == "OutOfMemoryError":
        say(event="error", message="the GPU ran out of memory. Close other programs that use it, try a shorter maximum length, or choose CPU only.")
    elif not issubclass(kind, KeyboardInterrupt):
        say(event="error", message=f"{kind.__name__}: {value}")


sys.excepthook = unexpected


p = argparse.ArgumentParser()
p.add_argument("--base", required=True, help="a Hugging Face folder, or a .gguf file")
p.add_argument("--data", required=True, help="a file, or a Hugging Face dataset id")
p.add_argument("--out", required=True, help="folder for the merged model")
p.add_argument("--adapter", required=True, help="folder for the LoRA adapter")
p.add_argument("--epochs", type=int, default=2)
p.add_argument("--max-len", type=int, default=1024)
p.add_argument("--device", choices=["cuda", "cpu"], default="cuda")
p.add_argument("--rank", type=int, default=16)
p.add_argument("--lr", type=float, default=2e-4)
p.add_argument("--batch", type=int, default=8, help="examples per update")
p.add_argument("--seed", type=int, default=0)
a = p.parse_args()
# Plain PyTorch layers rather than compiled kernels fetched from the Hub while loading.
os.environ.setdefault("USE_HUB_KERNELS", "NO")

say(event="status", message="starting PyTorch")
import torch  # noqa: E402  (slow, so after the arguments are checked)
import datasets  # noqa: E402
from peft import LoraConfig, PeftModel, get_peft_model  # noqa: E402
from transformers import AutoModelForCausalLM, AutoTokenizer, BitsAndBytesConfig  # noqa: E402
from transformers.utils import logging as hf_logging  # noqa: E402

hf_logging.set_verbosity_error()
datasets.disable_progress_bars()
random.seed(a.seed)
torch.manual_seed(a.seed)
cuda = a.device == "cuda"
if cuda and not torch.cuda.is_available():
    fail("PyTorch cannot use the GPU here. Choose CPU only with ctrl+g, or reinstall the training tools.")

# ---- data ----

def load_rows(spec):
    path = os.path.expanduser(spec)
    if os.path.exists(path):
        ext = path.lower().rsplit(".", 1)[-1]
        if ext in ("txt", "md"):
            with open(path, encoding="utf-8", errors="replace") as f:
                return [{"text": f.read()}]
        kind = {"jsonl": "json", "json": "json", "csv": "csv", "parquet": "parquet"}.get(ext)
        if not kind:
            fail(f"{os.path.basename(path)}: use a .jsonl, .json, .csv, .parquet, .txt or .md file")
        return datasets.load_dataset(kind, data_files=path, split="train")
    name, _, split = spec.partition("@")
    try:
        return datasets.load_dataset(name, split=split or "train")
    except Exception as e:  # the library raises many kinds
        fail(f"could not load the dataset {spec}: {e}")


ROLES = {"human": "user", "user": "user", "gpt": "assistant", "assistant": "assistant", "model": "assistant", "bot": "assistant", "system": "system"}


def to_example(row):
    """Returns ("chat", messages) or ("text", text), or None."""
    for key in ("messages", "conversations", "conversation"):
        if isinstance(row.get(key), list):
            msgs = []
            for m in row[key]:
                role = ROLES.get(str(m.get("role", m.get("from", ""))).lower())
                content = m.get("content", m.get("value"))
                if role and isinstance(content, str):
                    msgs.append({"role": role, "content": content})
            while msgs and msgs[-1]["role"] != "assistant":
                msgs.pop()
            return ("chat", msgs) if len(msgs) >= 2 else None
    ask = next((row[k] for k in ("prompt", "instruction", "question", "input", "query") if isinstance(row.get(k), str) and row[k].strip()), None)
    answer = next((row[k] for k in ("completion", "response", "output", "answer", "chosen") if isinstance(row.get(k), str) and row[k].strip()), None)
    if ask is not None and answer is not None:
        if isinstance(row.get("instruction"), str) and isinstance(row.get("input"), str) and row["input"].strip() and ask == row["instruction"]:
            ask = row["instruction"] + "\n\n" + row["input"]
        msgs = [{"role": "user", "content": ask}, {"role": "assistant", "content": answer}]
        if isinstance(row.get("system"), str) and row["system"].strip():
            msgs.insert(0, {"role": "system", "content": row["system"]})
        return "chat", msgs
    for key in ("text", "content", "body"):
        if isinstance(row.get(key), str) and row[key].strip():
            return "text", row[key]
    return None


say(event="status", message="reading the training data")
rows = load_rows(a.data)
examples = [e for e in (to_example(r) for r in rows) if e]
if not examples:
    keys = ", ".join(sorted(rows[0].keys())) if len(rows) else "none"
    fail(f"no usable examples. Each row needs messages, prompt and completion, instruction and output, or text. The columns are: {keys}")

# ---- tokenizer ----

base = os.path.expanduser(a.base)
load = {"gguf_file": os.path.basename(base)} if base.endswith(".gguf") else {}
where = os.path.dirname(base) if load else base
say(event="status", message="reading the tokenizer")
tok = AutoTokenizer.from_pretrained(where, **load)
if load:
    # 4-bit loading and merging both need ordinary weights, so unpack the GGUF file once.
    say(event="status", message="unpacking the GGUF file into ordinary weights")
    unpacked = os.path.join(os.path.dirname(os.path.abspath(a.out)), "base")
    try:
        # Newer transformers keep GGUF weights packed unless asked to unpack them.
        try:
            from transformers import GgufConfig
            unpack = {"quantization_config": GgufConfig(dequantize=True)}
        except ImportError:
            unpack = {}
        m = AutoModelForCausalLM.from_pretrained(where, dtype=torch.bfloat16, low_cpu_mem_usage=True, **load, **unpack)
    except (ValueError, KeyError) as e:
        fail(f"this model cannot be trained here: {e}")
    # The weights are plain 16-bit numbers now; only the GGUF marker stops them being saved.
    m.hf_quantizer = None
    m.is_quantized = False
    if hasattr(m.config, "quantization_config"):
        del m.config.quantization_config
    m.save_pretrained(unpacked, safe_serialization=True, max_shard_size="2GB")
    save_tokenizer(tok, unpacked)
    del m
    gc.collect()
    where, load = unpacked, {}
if tok.pad_token is None:
    tok.pad_token = tok.eos_token
eos = tok.eos_token or ""


def template(msgs, **kw):
    return tok.apply_chat_template(msgs, tokenize=False, enable_thinking=False, **kw)


if tok.chat_template:
    # What the template writes after a reply, such as <|im_end|>, which the
    # model must learn to end its replies with.
    probe = template([{"role": "user", "content": "x"}, {"role": "assistant", "content": "MARKER"}])
    after = probe.split("MARKER", 1)[1] if "MARKER" in probe else eos


def render(kind, value):
    """Returns the text, and how much of its start is not learned from."""
    if kind == "text":
        return value + eos, 0
    if not tok.chat_template:
        parts = [f"### {m['role'].title()}:\n{m['content']}\n\n" for m in value[:-1]]
        prefix = "".join(parts) + "### Assistant:\n"
        return prefix + value[-1]["content"] + eos, len(prefix)
    prefix = template(value[:-1], add_generation_prompt=True)
    full = template(value)
    if not full.startswith(prefix):
        full = prefix + value[-1]["content"] + after
    return full, len(prefix)


def encode(kind, value):
    text, skip = render(kind, value)
    ids = tok(text, add_special_tokens=False)["input_ids"]
    if kind == "text":
        return [(ids[i:i + a.max_len], [1] * len(ids[i:i + a.max_len])) for i in range(0, len(ids), a.max_len) if len(ids[i:i + a.max_len]) > 8]
    n = len(tok(text[:skip], add_special_tokens=False)["input_ids"])
    ids = ids[:a.max_len]
    learn = [0] * min(n, len(ids)) + [1] * max(0, len(ids) - n)
    return [(ids, learn)] if sum(learn) else []


say(event="status", message=f"preparing {len(examples)} examples")
items, cut = [], 0
for kind, value in examples:
    got = encode(kind, value)
    cut += any(len(ids) == a.max_len for ids, _ in got) and kind == "chat"
    items.extend(got)
if not items:
    fail(f"every example is longer than {a.max_len} tokens before its answer starts")
random.shuffle(items)
held = min(200, len(items) // 20) if len(items) >= 40 else 0
check, train = items[:held], items[held:]
steps_per_epoch = math.ceil(len(train) / a.batch)
total = steps_per_epoch * a.epochs
say(event="plan", examples=len(examples), pieces=len(items), held_out=held, tokens=sum(len(i) for i, _ in train),
    learned=sum(sum(m) for _, m in train), steps=total, cut=cut, kind=examples[0][0])

# ---- model ----

say(event="status", message="loading the model")
kw = dict(load, dtype=torch.bfloat16 if cuda else torch.float32, low_cpu_mem_usage=True)
if cuda:
    kw["quantization_config"] = BitsAndBytesConfig(load_in_4bit=True, bnb_4bit_quant_type="nf4", bnb_4bit_compute_dtype=torch.bfloat16, bnb_4bit_use_double_quant=True)
    kw["device_map"] = {"": 0}
try:
    model = AutoModelForCausalLM.from_pretrained(where, **kw)
except torch.cuda.OutOfMemoryError:
    fail("the GPU ran out of memory while loading the model. Close other programs that use it, or choose a smaller model.")
except (ValueError, KeyError) as e:
    fail(f"this model cannot be trained here: {e}")
model.config.use_cache = False
# Not prepare_model_for_kbit_training: it copies the embeddings to 32 bits, over a gigabyte for
# models with large vocabularies, and autocast keeps the 16-bit layers accurate enough.
model.gradient_checkpointing_enable(gradient_checkpointing_kwargs={"use_reentrant": False})
model.enable_input_require_grads()
model = get_peft_model(model, LoraConfig(r=a.rank, lora_alpha=2 * a.rank, lora_dropout=0.05, target_modules="all-linear", task_type="CAUSAL_LM"))
trainable = sum(p.numel() for p in model.parameters() if p.requires_grad)
device = next(model.parameters()).device


def loss_of(ids, learn):
    x = torch.tensor([ids], device=device)
    y = torch.tensor([[t if m else -100 for t, m in zip(ids, learn)]], device=device)
    with torch.autocast(device_type=device.type, dtype=torch.bfloat16, enabled=cuda):
        return model(input_ids=x, labels=y).loss


def evaluate():
    if not check:
        return None
    model.eval()
    with torch.no_grad():
        total_loss = sum(loss_of(i, m).item() for i, m in check) / len(check)
    model.train()
    return total_loss


opt = torch.optim.AdamW([p for p in model.parameters() if p.requires_grad], lr=a.lr, weight_decay=0.0)
warm = max(1, min(20, total // 20))
sched = torch.optim.lr_scheduler.LambdaLR(opt, lambda s: (s + 1) / warm if s < warm else 0.1 + 0.9 * 0.5 * (1 + math.cos(math.pi * (s - warm) / max(1, total - warm))))

try:
    first = evaluate()
    say(event="eval", epoch=0, loss=first, trainable=trainable)
    model.train()
    step, began = 0, time.time()
    for epoch in range(1, a.epochs + 1):
        random.shuffle(train)
        for s in range(steps_per_epoch):
            group = train[s * a.batch:(s + 1) * a.batch]
            done = 0.0
            for ids, learn in group:
                loss = loss_of(ids, learn) / len(group)
                loss.backward()
                done += loss.item()
            torch.nn.utils.clip_grad_norm_([p for p in model.parameters() if p.requires_grad], 1.0)
            opt.step()
            sched.step()
            opt.zero_grad(set_to_none=True)
            step += 1
            say(event="step", step=step, of=total, epoch=epoch, loss=done, seconds=time.time() - began)
        say(event="eval", epoch=epoch, loss=evaluate())
except torch.cuda.OutOfMemoryError:
    fail(f"the GPU ran out of memory while training. Try a shorter maximum length than {a.max_len}, close other programs that use the GPU, or choose CPU only.")

model.save_pretrained(a.adapter)
del model, opt
gc.collect()
if cuda:
    torch.cuda.empty_cache()

# ---- merge ----

say(event="status", message="merging what it learned into the model")
kw = dict(load, dtype=torch.bfloat16, low_cpu_mem_usage=True)
merged = PeftModel.from_pretrained(AutoModelForCausalLM.from_pretrained(where, **kw), a.adapter).merge_and_unload()
merged.config.use_cache = True
merged.save_pretrained(a.out, safe_serialization=True, max_shard_size="2GB")
save_tokenizer(tok, a.out)
say(event="done", out=a.out)
