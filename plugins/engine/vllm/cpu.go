// Package vllm defines the pinned Linux/arm64 CPU qualification profile.
package vllm

const (
	Profile            = "qwen3-0.6b-vllm-cpu"
	Image              = "vllm/vllm-openai-cpu@sha256:b520027f79d524e7254b7cb652efbf8f8e05fa792df650c3f3e382a708f889f9"
	Commit             = "c1899de289a04d12100db370d81485cdf75e47ca"
	Revision           = Image + "/" + Commit + "/cpu-v1"
	Directory          = "qwen-vllm"
	AdapterModel       = "gridhelm-adapter"
	BaseURL            = "https://huggingface.co/Qwen/Qwen3-0.6B/resolve/" + Commit + "/"
	MemoryMin    int64 = 6 << 30
)

type Artifact struct {
	Name   string
	Size   int64
	SHA256 string
}

var Artifacts = []Artifact{
	{"config.json", 726, "660db3b73d788119c04535e48cf9be5f55bc3100841a718637ae695b442f27dd"},
	{"generation_config.json", 239, "2325da0f15bb848e018c5ae071b7943332e9f871d6b60e2ed22ca97d4cb993d2"},
	{"merges.txt", 1671853, "8831e4f1a044471340f7c0a83d7bd71306a5b867e95fd870f74d0c5308a904d5"},
	{"model.safetensors", 1503300328, "f47f71177f32bcd101b7573ec9171e6a57f4f4d31148d38e382306f42996874b"},
	{"tokenizer.json", 11422654, "aeb13307a71acd8fe81861d94ad54ab689df773318809eed3cbe794b4492dae4"},
	{"tokenizer_config.json", 9732, "d5d09f07b48c3086c508b30d1c9114bd1189145b74e982a265350c923acd8101"},
	{"vocab.json", 2776833, "ca10d7e9fb3ed18575dd1e277a2579c16d108e32f27439684afa0e10b1440910"},
}

func Args() []string {
	return []string{"--shm-size", "512m", "-e", "HF_HUB_OFFLINE=1", "-e", "VLLM_CPU_OMP_THREADS_BIND=auto", "-e", "VLLM_CPU_NUM_OF_RESERVED_CPU=1", Image,
		"/cache/" + Directory, "--served-model-name", "qwen3:0.6b", "--host", "0.0.0.0", "--port", "11434", "--dtype", "bfloat16",
		"--kv-cache-memory-bytes", "134217728", "--max-model-len", "512", "--max-num-seqs", "2", "--enforce-eager", "--enable-auto-tool-choice", "--tool-call-parser", "hermes"}
}

func AdapterArgs() []string {
	return append(Args(), "--enable-lora", "--max-loras", "1", "--max-lora-rank", "8", "--lora-modules", AdapterModel+"=/adapter")
}
