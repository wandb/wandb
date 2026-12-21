package filestream

import (
	"fmt"
	"math"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"

	"github.com/wandb/simplejsonext"

	spb "github.com/wandb/wandb/core/pkg/service_go_proto"
)

const encodeSmall = 10_000

var whaleWorkload = encodeWorkload{"whale", 100_000}

type encodeWorkload struct {
	name  string
	width int
}

var encodeWorkloads = []encodeWorkload{
	{"narrow_numeric", 8},
	{"dense_numeric", 256},
	{"sparse_mixed", 32},
	{"wide_mixed", 2048},
	{"nested_json", 64},
	whaleWorkload,
}

func (w encodeWorkload) records(tb testing.TB, cells int) []*spb.HistoryRecord {
	tb.Helper()
	rng := rand.New(rand.NewPCG(7, 11))
	width := min(w.width, cells)
	if w == whaleWorkload && cells == 100_000 {
		width = 10_000
	}
	keySpace := width
	if w.name == "sparse_mixed" {
		keySpace = 2048
	}
	keys := w.keys(keySpace)

	records := make([]*spb.HistoryRecord, (cells+width-1)/width)
	for row := range records {
		n := min(width, cells-row*width)
		items := make([]*spb.HistoryItem, 0, n+2)
		if w == whaleWorkload {
			items = append(
				items,
				&spb.HistoryItem{Key: "_step", ValueJson: strconv.Itoa(row)},
				&spb.HistoryItem{
					Key:       "_timestamp",
					ValueJson: fmt.Sprintf("%.3f", 1.7e9+float64(row)*0.5),
				},
			)
		}
		for col := range n {
			key := col
			if w.name == "sparse_mixed" {
				key = (row*37 + col*61) % keySpace
			}
			value := w.value(row, col, width, rng)
			valueJSON, err := simplejsonext.MarshalToString(value)
			if err != nil {
				tb.Fatal("could not encode fixture cell")
			}
			items = append(items, &spb.HistoryItem{Key: keys[key], ValueJson: valueJSON})
		}
		records[row] = &spb.HistoryRecord{Item: items}
	}
	return records
}

func (w encodeWorkload) keys(keySpace int) []string {
	keys := make([]string, keySpace)
	for i := range keys {
		switch w.name {
		case "whale":
			keys[i] = whaleKey(i)
		case "sparse_mixed":
			keys[i] = fmt.Sprintf("sparse_%04d", i)
		case "wide_mixed":
			keys[i] = fmt.Sprintf("wide_%05d", i)
		case "nested_json":
			keys[i] = fmt.Sprintf("media_%03d", i)
		default:
			keys[i] = fmt.Sprintf("metric_%04d", i)
		}
	}
	return keys
}

func (w encodeWorkload) value(row, col, width int, rng *rand.Rand) any {
	switch w.name {
	case "whale":
		if col%5 == 0 {
			return rng.Int64N(1_000_000)
		}
		return rng.NormFloat64()
	case "nested_json":
		return map[string]any{
			"values": []int{row, col, row + col},
			"metadata": map[string]any{
				"group": fmt.Sprintf("g%d", col%8), "active": col%2 == 0,
			},
		}
	case "sparse_mixed", "wide_mixed":
		switch col % 5 {
		case 0:
			return nil
		case 1:
			return (row+col)%2 == 0
		case 2:
			return float64(row*31+col) / 7
		case 3:
			return strings.Repeat(string(rune('a'+col%26)), 8+(row+col)%96)
		default:
			return []any{row, col, map[string]int{"bucket": col % 16}}
		}
	default:
		if row == 0 {
			switch col {
			case 0:
				return math.NaN()
			case 1:
				return math.Inf(1)
			case 2:
				return math.Inf(-1)
			}
		}
		return float64(row*width+col) / 10
	}
}

// These templates match Gorilla's domain/filestream/ingest/fixtures.GenLines.
func whaleKey(k int) string {
	switch k % 5 {
	case 0:
		return fmt.Sprintf("loss_%d", k)
	case 1:
		return fmt.Sprintf("eval/whale/deep/metric_%06d", k)
	case 2:
		suites := [...]string{
			"mmlu_pro", "gsm8k", "human_eval", "truthful_qa", "arc_challenge",
			"hellaswag", "big_bench_hard", "agi_eval", "math_500", "gpqa_diamond",
		}
		return fmt.Sprintf(
			"eval/%s/sample_%08x/logprob",
			suites[k%len(suites)],
			whaleHash(k, 0xe7a1)&0xffffffff,
		)
	case 3:
		return fmt.Sprintf(
			"runs/%016x/moe/expert_%03d/router_z_loss",
			whaleHash(k/64, 0x5eed),
			k%64,
		)
	default:
		return fmt.Sprintf(
			"experiment/hyperparameter_sweep_2026q3/trial_%012x/transformer_stack/block_%03d/attention_head_%02d/gradient_l2_norm_ema",
			whaleHash(k, 0x7a1a1)&0xffffffffffff,
			k%128,
			k%16,
		)
	}
}

func whaleHash(k int, salt uint64) uint64 {
	h := uint64(14695981039346656037) ^ salt
	for i := range 8 {
		h ^= uint64(k>>(i*8)) & 0xff
		h *= 1099511628211
	}
	return h
}
