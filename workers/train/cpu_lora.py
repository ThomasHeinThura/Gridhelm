"""Run the bounded Qwen3 CPU LoRA feasibility recipe offline."""

import argparse
import hashlib
import json
import math
import os
import shutil
import signal
import sys
import tempfile
import time
from pathlib import Path

os.environ["HF_HUB_OFFLINE"] = "1"
os.environ["HF_HUB_DISABLE_TELEMETRY"] = "1"
os.environ["TOKENIZERS_PARALLELISM"] = "false"

import torch
from peft import LoraConfig, PeftModel, TaskType, get_peft_model
from transformers import AutoModelForCausalLM, AutoTokenizer, GenerationConfig

from cpu_lora_checkpoint import restore_checkpoint, write_checkpoint
from evaluation_report import GENERATION, MAX_REPORT_BYTES, POLICY, SCORER, bounded_read, summarize, test_records, verify

SEED = 2026
THREADS = 4
TOKEN_LIMIT = 128
EXAMPLES = 4
EPOCHS = 3
STEPS = EXAMPLES * EPOCHS
RECIPE = "qwen3-0.6b-cpu-lora-v1"
EVALUATED_RECIPE = "qwen3-0.6b-cpu-lora-eval-v1"
BASE = json.loads(Path(__file__).with_name("qwen3-0.6b-cpu-pins.json").read_text())
ADAPTER_FILES = ("adapter_config.json", "adapter_model.safetensors")


def checksum(path):
    with path.open("rb") as handle:
        return hashlib.file_digest(handle, "sha256").hexdigest()


def base_model(base):
    expected = BASE["files"]
    if sorted(path.name for path in base.iterdir()) != sorted(expected):
        raise ValueError("pinned Qwen3 model file inventory mismatch")
    actual = {name: checksum(base / name) for name in expected}
    if actual != expected:
        raise ValueError("pinned Qwen3 model file digest mismatch")
    tokenizer = AutoTokenizer.from_pretrained(base, trust_remote_code=False, local_files_only=True)
    model = AutoModelForCausalLM.from_pretrained(
        base, dtype=torch.float32, use_safetensors=True,
        trust_remote_code=False, local_files_only=True, attn_implementation="eager",
    ).to("cpu")
    return tokenizer, model


def prompt_ids(tokenizer, prompt):
    return tokenizer.apply_chat_template(
        [{"role": "user", "content": prompt}], tokenize=True,
        add_generation_prompt=True, enable_thinking=False,
    )


def training_examples(tokenizer, path, expected_digest):
    with path.open("rb") as handle:
        data = handle.read(1_048_577)
    if len(data) > 1_048_576 or hashlib.sha256(data).hexdigest() != expected_digest:
        raise ValueError("training fixture exceeds its limit or has a digest mismatch")
    examples = []
    for row, line in enumerate(data.splitlines(), start=1):
        if row > EXAMPLES:
            raise ValueError(f"expected {EXAMPLES} training records")
        record = json.loads(line.decode("utf-8"))
        if (
            not isinstance(record, dict)
            or set(record) != {"prompt", "response"}
            or not all(isinstance(text, str) and text.strip() for text in record.values())
        ):
            raise ValueError(f"training row {row} requires a prompt and response")
        prefix = prompt_ids(tokenizer, record["prompt"])
        answer = tokenizer.encode(record["response"], add_special_tokens=False) + [tokenizer.eos_token_id]
        tokens = prefix + answer
        if len(tokens) > TOKEN_LIMIT or len(answer) < 2:
            raise ValueError(f"training row {row} must fit the {TOKEN_LIMIT}-token limit")
        examples.append((
            torch.tensor([tokens]),
            torch.tensor([[-100] * len(prefix) + answer]),
        ))
    if len(examples) != EXAMPLES:
        raise ValueError(f"expected {EXAMPLES} training records")
    return examples


def train(tokenizer, model, args):
    examples = training_examples(tokenizer, args.train, args.train_sha256)
    model = get_peft_model(model, LoraConfig(
        task_type=TaskType.CAUSAL_LM, r=4, lora_alpha=8, target_modules=["q_proj", "v_proj"],
    ))
    model.train()
    weights = {name: param for name, param in model.named_parameters() if param.requires_grad}
    snapshots = {name: param.detach().clone() for name, param in weights.items()}
    optimizer = torch.optim.AdamW(weights.values(), lr=0.001)

    scheduler = torch.optim.lr_scheduler.ConstantLR(optimizer, factor=1.0, total_iters=STEPS)
    inputs = {
        "recipe": RECIPE, "base_revision": BASE["revision"],
        "seed": SEED, "train_sha256": args.train_sha256,
    }
    if args.test is not None:
        inputs.update(recipe=EVALUATED_RECIPE, test_sha256=args.test_sha256)
    losses = []
    if args.resume:
        losses = restore_checkpoint(
            args.resume, args.resume_sha256, inputs, weights, optimizer, scheduler, EXAMPLES, STEPS,
        )
    starting_step = len(losses)
    if args.stop_after_step and args.stop_after_step <= starting_step:
        raise ValueError("checkpoint step must advance the restored training position")
    stop_requested = False

    def request_stop(_signal, _frame):
        nonlocal stop_requested
        stop_requested = True

    if args.checkpoint is not None:
        signal.signal(signal.SIGTERM, request_stop)
    for ids, labels in (examples * EPOCHS)[starting_step:]:
        if stop_requested:
            break
        optimizer.zero_grad(set_to_none=True)
        loss = model(input_ids=ids, labels=labels, use_cache=False).loss
        if not math.isfinite(loss.item()):
            raise RuntimeError("non-finite training loss")
        loss.backward()
        optimizer.step()
        scheduler.step()
        losses.append(loss.item())
        if args.checkpoint is not None:
            print(json.dumps({"event": "optimizer_step", "completed_steps": len(losses)}),
                  file=sys.stderr, flush=True)
        if len(losses) == args.stop_after_step:
            break
    if stop_requested or len(losses) == args.stop_after_step:
        if losses:
            next_row = len(losses) % EXAMPLES
            digest = write_checkpoint(
                args.checkpoint, inputs, weights, optimizer, scheduler, losses, next_row,
            )
            print(json.dumps({
                "completed_steps": len(losses), "next_row": next_row, "checkpoint_sha256": digest,
            }), flush=True)
        return 128 + signal.SIGTERM if stop_requested else 0
    changed = sum(not torch.equal(snapshots[name], param) for name, param in weights.items())
    if not changed or not all(torch.isfinite(param).all().item() for param in weights.values()):
        raise RuntimeError("adapter weights did not change or are non-finite")
    with tempfile.TemporaryDirectory(prefix=".cpu-lora-", dir=args.adapter.parent) as stage:
        model.save_pretrained(stage, safe_serialization=True, save_embedding_layers=False)
        os.rename(stage, args.adapter)
    digests = {name: checksum(args.adapter / name) for name in ADAPTER_FILES}
    if args.test is not None:
        # Reload the published adapter and pinned base in a fresh Python process.
        os.execv(sys.executable, [
            sys.executable, __file__, "--base", str(args.base), "--adapter", str(args.adapter),
            "evaluate", "--test", str(args.test), "--test-sha256", args.test_sha256,
            "--report", str(args.report), "--config-sha256", digests[ADAPTER_FILES[0]],
            "--weights-sha256", digests[ADAPTER_FILES[1]], "--managed",
        ])
    print(json.dumps({
        **inputs, "start_step": starting_step,
        "steps": len(losses), "loss": losses, "changed_tensors": changed,
        "trainable_parameters": sum(p.numel() for p in weights.values()),
        "adapter": digests,
    }))


def load_adapter(base, args):
    expected = dict(zip(ADAPTER_FILES, (args.config_sha256, args.weights_sha256), strict=True))
    if {name: checksum(args.adapter / name) for name in ADAPTER_FILES} != expected:
        raise ValueError("adapter file digest mismatch")
    return PeftModel.from_pretrained(base, args.adapter, local_files_only=True).eval()


@torch.inference_mode()
def completion(tokenizer, model, prompt):
    tokens = torch.tensor([prompt_ids(tokenizer, prompt)])
    if not prompt.strip() or tokens.numel() > TOKEN_LIMIT:
        raise ValueError(f"inference prompt must fit the {TOKEN_LIMIT}-token limit")
    answer = model.generate(
        input_ids=tokens, attention_mask=torch.ones_like(tokens),
        use_model_defaults=False,
        generation_config=GenerationConfig(
            **GENERATION, eos_token_id=tokenizer.eos_token_id, pad_token_id=tokenizer.eos_token_id,
        ),
    )[0, tokens.shape[1]:]
    return tokenizer.decode(answer, skip_special_tokens=True).strip(), len(answer)


def infer(tokenizer, base, args):
    text, tokens = completion(tokenizer, load_adapter(base, args), args.prompt)
    if not text:
        raise RuntimeError("reloaded adapter generated no response")
    print(json.dumps({"generated_tokens": tokens, "completion": text}))


def evaluate(tokenizer, base, args):
    records = test_records(args.test, args.test_sha256)
    rows = [{"row": i, "expected": row["response"].strip()} for i, row in enumerate(records, 1)]
    for role in ("base", "candidate"):
        model = base.eval() if role == "base" else load_adapter(base, args)
        for record, row in zip(records, rows, strict=True):
            started = time.perf_counter_ns()
            row[role], _ = completion(tokenizer, model, record["prompt"])
            row[role + "_latency_ns"] = time.perf_counter_ns() - started
    adapter = dict(zip(ADAPTER_FILES, (args.config_sha256, args.weights_sha256), strict=True))
    recipe = EVALUATED_RECIPE if args.managed else RECIPE
    report = {
        "version": 1, "scorer": SCORER, "policy": POLICY, "generation": GENERATION,
        "test_sha256": args.test_sha256, "recipe": recipe, "base_revision": BASE["revision"], "rows": rows,
        "adapter": adapter,
        "summary": summarize(rows, records),
    }
    with tempfile.TemporaryDirectory(prefix=".evaluation-", dir=args.report.parent) as stage:
        path = Path(stage) / "result.json"
        fd = os.open(path, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
        with os.fdopen(fd, "w", encoding="utf-8") as file:
            json.dump(report, file, allow_nan=False)
            file.write("\n")
            file.flush()
            os.fsync(file.fileno())
        os.link(path, args.report)
        directory = os.open(args.report.parent, os.O_RDONLY | os.O_DIRECTORY)
        try:
            os.fsync(directory)
        finally:
            os.close(directory)
    if args.managed:
        data = bounded_read(args.report, MAX_REPORT_BYTES)
        saved = json.loads(data)
        summary = verify(saved, records, args.test_sha256)
        if saved.get("base_revision") != BASE["revision"] or saved.get("adapter") != adapter or saved.get("recipe") != recipe:
            raise ValueError("evaluation artifact provenance mismatch")
        print(json.dumps({
            "adapter": adapter,
            "evaluation": {
                **summary, "test_sha256": args.test_sha256,
                "report_sha256": hashlib.sha256(data).hexdigest(),
            },
        }))
    else:
        print(json.dumps(report["summary"]))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base", type=Path, required=True)
    parser.add_argument("--adapter", type=Path, required=True)
    commands = parser.add_subparsers(dest="command", required=True)
    training = commands.add_parser("train")
    training.add_argument("--train", type=Path, required=True)
    training.add_argument("--train-sha256", required=True)
    training.add_argument("--checkpoint", type=Path)
    training.add_argument("--stop-after-step", type=int)
    training.add_argument("--resume", type=Path)
    training.add_argument("--resume-sha256")
    training.add_argument("--test", type=Path)
    training.add_argument("--test-sha256")
    training.add_argument("--report", type=Path)
    inference = commands.add_parser("infer")
    inference.add_argument("--prompt", required=True)
    evaluation = commands.add_parser("evaluate")
    evaluation.add_argument("--test", type=Path, required=True)
    evaluation.add_argument("--test-sha256", required=True)
    evaluation.add_argument("--report", type=Path, required=True)
    evaluation.add_argument("--managed", action="store_true", help=argparse.SUPPRESS)
    for reader in (inference, evaluation):
        reader.add_argument("--config-sha256", required=True)
        reader.add_argument("--weights-sha256", required=True)
    args = parser.parse_args()
    if args.command == "train":
        if args.test is not None or args.test_sha256 is not None or args.report is not None:
            if args.test is None or args.test_sha256 is None or args.report is None or args.stop_after_step is not None:
                parser.error("managed evaluation requires test split, digest, report and a full training run")
            if args.report.exists():
                parser.error("evaluation report already exists")
        if args.stop_after_step is not None:
            if args.checkpoint is None:
                parser.error("--stop-after-step requires --checkpoint")
            if not 1 <= args.stop_after_step < STEPS:
                parser.error(f"checkpoint step must be between 1 and {STEPS - 1}")
        if args.checkpoint is not None and args.checkpoint.exists():
            parser.error("checkpoint output already exists")
        if (args.resume is None) != (args.resume_sha256 is None):
            parser.error("--resume and --resume-sha256 must be supplied together")
        if args.adapter.exists():
            parser.error("adapter output already exists")
        if shutil.disk_usage(args.adapter.parent).free < (64 << 20):
            parser.error("adapter output requires 64 MiB free")
    torch.manual_seed(SEED)
    torch.set_num_threads(THREADS)
    torch.use_deterministic_algorithms(True)
    try:
        if args.command == "train" and args.test is not None:
            test_records(args.test, args.test_sha256)
        tokenizer, model = base_model(args.base)
        return {"train": train, "infer": infer, "evaluate": evaluate}[args.command](tokenizer, model, args)
    except (OSError, ValueError, RuntimeError) as error:
        parser.exit(1, f"{error}\n")


if __name__ == "__main__":
    raise SystemExit(main())
