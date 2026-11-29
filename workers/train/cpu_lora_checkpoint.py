"""Persist one completed optimizer step of the bounded CPU LoRA recipe."""

import hashlib
import json
import math
import os
import stat
import tempfile

import torch
from safetensors import SafetensorError
from safetensors.torch import load, save

MAX_BYTES = 16 << 20
MAX_METADATA = 8 << 10
STATE_FIELDS = ("step", "exp_avg", "exp_avg_sq")
FORMAT = "gridhelm-cpu-lora-checkpoint-v1"


def write_checkpoint(path, inputs, weights, optimizer, scheduler, losses, next_row):
    metadata = {
        "format": FORMAT,
        "inputs": inputs,
        "completed_steps": len(losses),
        "next_row": next_row,
        "scheduler": scheduler.state_dict(),
        "loss": losses,
    }
    raw = json.dumps(metadata, sort_keys=True, allow_nan=False).encode("utf-8")
    tensors = {"metadata": torch.tensor(list(raw), dtype=torch.uint8), "rng": torch.get_rng_state()}
    for name, param in weights.items():
        tensors["weight/" + name] = param.detach().clone()
        for field in STATE_FIELDS:
            tensors[f"{field}/{name}"] = optimizer.state[param][field]
    payload = save(tensors)
    if len(payload) > MAX_BYTES:
        raise ValueError("checkpoint exceeds its size limit")

    fd, staged = tempfile.mkstemp(prefix=".checkpoint-", dir=path.parent)
    try:
        with os.fdopen(fd, "wb") as file:
            file.write(payload)
            file.flush()
            os.fsync(file.fileno())
        os.link(staged, path)
        directory = os.open(path.parent, os.O_RDONLY | os.O_DIRECTORY)
        try:
            os.fsync(directory)
        finally:
            os.close(directory)
    finally:
        os.unlink(staged)
    return hashlib.sha256(payload).hexdigest()


def read_checkpoint(path, digest):
    flags = os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK
    with os.fdopen(os.open(path, flags), "rb") as file:
        if not stat.S_ISREG(os.fstat(file.fileno()).st_mode):
            raise ValueError("checkpoint must be a regular file")
        payload = file.read(MAX_BYTES + 1)
    if len(payload) > MAX_BYTES or hashlib.sha256(payload).hexdigest() != digest:
        raise ValueError("checkpoint digest or size mismatch")
    try:
        tensors = load(payload)
        raw = tensors.pop("metadata")
        if raw.dtype != torch.uint8 or raw.ndim != 1 or raw.numel() > MAX_METADATA:
            raise ValueError("invalid checkpoint metadata tensor")
        metadata = json.loads(bytes(raw.tolist()))
        if not isinstance(metadata, dict):
            raise ValueError("invalid checkpoint metadata")
    except (KeyError, ValueError, SafetensorError) as error:
        raise ValueError("invalid checkpoint encoding") from error
    return metadata, tensors


def restore_checkpoint(path, digest, inputs, weights, optimizer, scheduler, rows, total_steps):
    metadata, tensors = read_checkpoint(path, digest)
    if metadata.get("format") != FORMAT or metadata.get("inputs") != inputs:
        raise ValueError("checkpoint does not match the recipe, base and training data")

    step, losses = metadata.get("completed_steps"), metadata.get("loss")
    next_row = metadata.get("next_row")
    if (
        type(step) is not int or not 1 <= step <= total_steps
        or type(next_row) is not int or next_row != step % rows
        or not isinstance(losses, list) or len(losses) != step
        or any(type(loss) is not float or not math.isfinite(loss) for loss in losses)
    ):
        raise ValueError("invalid checkpoint training position")
    expected_scheduler = scheduler.state_dict() | {"last_epoch": step, "_step_count": step + 1}
    if metadata.get("scheduler") != expected_scheduler:
        raise ValueError("invalid checkpoint scheduler state")

    try:
        rng = tensors.pop("rng")
        expected_rng = torch.get_rng_state()
        if rng.shape != expected_rng.shape or rng.dtype != expected_rng.dtype:
            raise ValueError("invalid checkpoint RNG state")
        with torch.no_grad():
            for name, param in weights.items():
                weight = tensors.pop("weight/" + name)
                state = {field: tensors.pop(f"{field}/{name}") for field in STATE_FIELDS}
                if (
                    weight.shape != param.shape or weight.dtype != param.dtype
                    or not torch.isfinite(weight).all()
                    or any(state[f].shape != param.shape or state[f].dtype != param.dtype
                           or not torch.isfinite(state[f]).all() for f in ("exp_avg", "exp_avg_sq"))
                    or state["step"].ndim != 0 or state["step"].dtype != torch.float32
                    or state["step"].item() != step
                ):
                    raise ValueError("invalid checkpoint adapter or optimizer tensor")
                param.copy_(weight)
                optimizer.state[param] = state
    except KeyError as error:
        raise ValueError("checkpoint is missing a required tensor") from error
    if tensors:
        raise ValueError("checkpoint contains unexpected tensors")
    scheduler.load_state_dict(metadata["scheduler"])
    torch.set_rng_state(rng)
    return losses
