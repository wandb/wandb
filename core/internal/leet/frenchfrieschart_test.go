package leet_test

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/stretchr/testify/require"

	"github.com/wandb/wandb/core/internal/leet"
	"github.com/wandb/wandb/core/internal/observability"
)

func TestFrenchFriesChart_UsesProvidedPalette(t *testing.T) {
	palette := []leet.AdaptiveColor{
		{Light: lipgloss.Color("#112233"), Dark: lipgloss.Color("#112233")},
		{Light: lipgloss.Color("#445566"), Dark: lipgloss.Color("#445566")},
		{Light: lipgloss.Color("#778899"), Dark: lipgloss.Color("#778899")},
	}

	chart := leet.NewFrenchFriesChart(&leet.FrenchFriesChartParams{
		Width:  8,
		Height: 2,
		Def: &leet.MetricDef{
			Name:       "GPU Utilization",
			Unit:       leet.UnitPercent,
			MinY:       0,
			MaxY:       100,
			Percentage: true,
		},
		Colors: palette,
		Now:    time.Unix(1_700_000_000, 0),
	})

	low := lipgloss.NewStyle().Foreground(palette[0]).Render("█")
	high := lipgloss.NewStyle().Foreground(palette[len(palette)-1]).Render("█")
	require.Equal(t, low, chart.TestColorForValue(0))
	require.Equal(t, high, chart.TestColorForValue(100))
}

func TestFrenchFriesChart_AlignsMetricsByTimestamp(t *testing.T) {
	def := &leet.MetricDef{
		Name:       "GPU Utilization",
		Unit:       leet.UnitPercent,
		MinY:       0,
		MaxY:       100,
		Percentage: true,
	}

	chart := leet.NewFrenchFriesChart(&leet.FrenchFriesChartParams{
		Width:  8,
		Height: 2,
		Def:    def,
		Now:    time.Unix(1_700_000_000, 0),
	})

	chart.AddDataPoint("GPU 0", 100, 10)
	chart.AddDataPoint("GPU 1", 100, 90)
	chart.AddDataPoint("GPU 0", 101, 20)
	chart.AddDataPoint("GPU 1", 101, 80)

	require.Equal(t, 2, chart.TestSampleCount(), "same-timestamp samples should share a column")
}

func TestFrenchFriesChart_RetainsHistoryBeyondVisibleWidth(t *testing.T) {
	def := &leet.MetricDef{
		Name:       "GPU Utilization",
		Unit:       leet.UnitPercent,
		MinY:       0,
		MaxY:       100,
		Percentage: true,
	}

	chart := leet.NewFrenchFriesChart(&leet.FrenchFriesChartParams{
		Width:  4,
		Height: 3,
		Def:    def,
		Now:    time.Unix(1_700_000_000, 0),
	})

	for i := range 10 {
		chart.AddDataPoint("GPU 0", int64(100+i), float64(i*10))
	}

	require.Equal(t, 10, chart.TestSampleCount())
}

func TestFrenchFriesChart_ScrollsRowsThatDoNotFit(t *testing.T) {
	def := &leet.MetricDef{
		Name:       "GPU Utilization",
		Unit:       leet.UnitPercent,
		MinY:       0,
		MaxY:       100,
		Percentage: true,
	}

	chart := leet.NewFrenchFriesChart(&leet.FrenchFriesChartParams{
		Width:  12,
		Height: 3,
		Def:    def,
		Now:    time.Unix(1_700_000_000, 0),
	})

	for gpu := 0; gpu < 8; gpu++ {
		chart.AddDataPoint("GPU "+strconv.Itoa(gpu), 100, float64(gpu)*10)
	}

	require.Equal(t, []string{"GPU 0", "GPU 1"}, chart.TestVisibleSeries())
	require.Equal(t, "[0-1/8]", chart.TestTitleDetail())
	require.False(t, chart.ScrollRows(-1))

	require.True(t, chart.ScrollRows(3))
	require.Equal(t, []string{"GPU 3", "GPU 4"}, chart.TestVisibleSeries())
	require.Equal(t, "[3-4/8]", chart.TestTitleDetail())

	require.True(t, chart.ScrollRows(100))
	require.Equal(t, []string{"GPU 6", "GPU 7"}, chart.TestVisibleSeries())
	require.False(t, chart.ScrollRows(1))
}

func TestFrenchFriesChart_InspectionShowsValuesForWholeColumn(t *testing.T) {
	def := &leet.MetricDef{
		Name:       "GPU Utilization",
		Unit:       leet.UnitPercent,
		MinY:       0,
		MaxY:       100,
		Percentage: true,
	}

	start := time.Unix(1_700_000_000, 0)
	chart := leet.NewFrenchFriesChart(&leet.FrenchFriesChartParams{
		Width:  32,
		Height: 4,
		Def:    def,
		Now:    start,
	})

	ts := start.Unix()
	chart.AddDataPoint("GPU 0", ts, 10)
	chart.AddDataPoint("GPU 1", ts, 50)
	chart.AddDataPoint("GPU 7", ts, 90)
	chart.SetViewWindow(float64(ts-1), float64(ts+1))
	chart.InspectAtDataX(float64(ts))

	view := stripANSI(chart.View())
	lines := strings.Split(view, "\n")
	require.Len(t, lines, 4)
	require.Contains(t, view, "│")
	require.Contains(t, lines[0], "0: 10%")
	require.Contains(t, lines[1], "1: 50%")
	require.Contains(t, lines[2], "7: 90%")
	require.Contains(t, lines[3], start.Local().Format("15:04"))
}

func TestSystemMetricsGrid_CycleFocusedChartMode(t *testing.T) {
	logger := observability.NewNoOpLogger()
	cfg := leet.NewConfigManager(filepath.Join(t.TempDir(), "config.json"), logger)
	_ = cfg.SetSystemRows(1)
	_ = cfg.SetSystemCols(1)

	grid := leet.NewSystemMetricsGrid(
		2*leet.MinMetricChartWidth,
		2*leet.MinMetricChartHeight,
		cfg,
		cfg.SystemGrid,
		leet.NewFocus(),
		leet.NewFilter(),
		logger,
	)

	baseTS := time.Unix(1_700_000_000, 0).Unix()
	for gpu := 0; gpu < 4; gpu++ {
		metric := "gpu." + strconv.Itoa(gpu) + ".gpu"
		grid.AddDataPoint(metric, baseTS, float64(25*(gpu+1)))
	}

	require.True(t, grid.HandleMouseClick(0, 0))
	require.False(t, grid.TestHeatmapModeAt(0, 0))
	require.False(t, grid.TestChartAt(0, 0).IsLogY())

	require.True(t, grid.TestCycleFocusedChartMode())
	require.False(t, grid.TestHeatmapModeAt(0, 0))
	require.True(t, grid.TestChartAt(0, 0).IsLogY())

	require.True(t, grid.TestCycleFocusedChartMode())
	require.True(t, grid.TestHeatmapModeAt(0, 0))
	require.True(t, grid.TestChartAt(0, 0).IsLogY())

	require.True(t, grid.TestCycleFocusedChartMode())
	require.False(t, grid.TestHeatmapModeAt(0, 0))
	require.False(t, grid.TestChartAt(0, 0).IsLogY())
}

func TestSystemMetricsGrid_GPUUtilizationUsesFrenchFriesChart(t *testing.T) {
	logger := observability.NewNoOpLogger()
	cfg := leet.NewConfigManager(filepath.Join(t.TempDir(), "config.json"), logger)
	_ = cfg.SetSystemRows(1)
	_ = cfg.SetSystemCols(1)

	grid := leet.NewSystemMetricsGrid(
		2*leet.MinMetricChartWidth,
		2*leet.MinMetricChartHeight,
		cfg,
		cfg.SystemGrid,
		leet.NewFocus(),
		leet.NewFilter(),
		logger,
	)

	baseTS := time.Unix(1_700_000_000, 0).Unix()
	for gpu := range 4 {
		metric := "gpu." + strconv.Itoa(gpu) + ".gpu"
		grid.AddDataPoint(metric, baseTS, float64(25*gpu))
	}

	chart := grid.TestFrenchFriesChartAt(0, 0)
	require.NotNil(t, chart)
}

func TestSystemMetricsGrid_FrenchFriesUsesConfiguredPalette(t *testing.T) {
	logger := observability.NewNoOpLogger()
	cfg := leet.NewConfigManager(filepath.Join(t.TempDir(), "config.json"), logger)
	_ = cfg.SetSystemRows(1)
	_ = cfg.SetSystemCols(1)
	require.NoError(t, cfg.SetFrenchFriesColorScheme("plasma"))

	grid := leet.NewSystemMetricsGrid(
		2*leet.MinMetricChartWidth,
		2*leet.MinMetricChartHeight,
		cfg,
		cfg.SystemGrid,
		leet.NewFocus(),
		leet.NewFilter(),
		logger,
	)

	baseTS := time.Unix(1_700_000_000, 0).Unix()
	for gpu := range 2 {
		metric := "gpu." + strconv.Itoa(gpu) + ".gpu"
		grid.AddDataPoint(metric, baseTS, float64(50*gpu))
	}

	chart := grid.TestFrenchFriesChartAt(0, 0)
	require.NotNil(t, chart)

	palette := leet.FrenchFriesColors("plasma")
	low := lipgloss.NewStyle().Foreground(palette[0]).Render("█")
	high := lipgloss.NewStyle().Foreground(palette[len(palette)-1]).Render("█")
	require.Equal(t, low, chart.TestColorForValue(0))
	require.Equal(t, high, chart.TestColorForValue(100))
}

func TestFrenchFriesChart_StableBuckets_AddingDataDoesNotShiftExisting(t *testing.T) {
	const series = leet.DefaultSystemMetricSeriesName // no label → plotWidth == width

	def := &leet.MetricDef{
		Name:       "GPU Utilization",
		Unit:       leet.UnitPercent,
		MinY:       0,
		MaxY:       100,
		Percentage: true,
	}

	chart := leet.NewFrenchFriesChart(&leet.FrenchFriesChartParams{
		Width:  10,
		Height: 2,
		Def:    def,
		Now:    time.Unix(1_700_000_000, 0),
	})

	// Fix the view window so it doesn't auto-adjust when we add data.
	// 10 buckets over [0, 100): each bucket covers 10 seconds.
	chart.SetViewWindow(0, 100)

	// Seed 10 samples, one per bucket.
	for i := range 10 {
		chart.AddDataPoint(series, int64(i*10), float64(i*10))
	}
	before := chart.TestBucketValues(series)

	// Add a new sample inside bucket 5 ([50, 60)).
	chart.AddDataPoint(series, 55, 42)
	after := chart.TestBucketValues(series)

	require.Equal(t, len(before), len(after))
	for i := range before {
		if i == 5 {
			// Bucket 5 now averages the original sample (50) with the
			// new one (42), so its value is expected to change.
			continue
		}
		require.InDelta(t, before[i], after[i], 0.001,
			"bucket %d should not change when data is added to bucket 5", i)
	}
}

func TestFrenchFriesChart_StableBuckets_AveragesWithinBucket(t *testing.T) {
	const series = leet.DefaultSystemMetricSeriesName

	def := &leet.MetricDef{
		Name:       "GPU Utilization",
		Unit:       leet.UnitPercent,
		MinY:       0,
		MaxY:       100,
		Percentage: true,
	}

	chart := leet.NewFrenchFriesChart(&leet.FrenchFriesChartParams{
		Width:  4,
		Height: 2,
		Def:    def,
		Now:    time.Unix(1_700_000_000, 0),
	})

	// 4-column chart with view window [0, 40): each bucket covers 10 seconds.
	chart.SetViewWindow(0, 40)

	// Put three samples in bucket 0 ([0, 10)).
	chart.AddDataPoint(series, 1, 20)
	chart.AddDataPoint(series, 3, 40)
	chart.AddDataPoint(series, 7, 60)

	vals := chart.TestBucketValues(series)
	require.InDelta(t, 40.0, vals[0], 0.001, "bucket 0 should be average of 20,40,60")
}

func TestFrenchFriesChart_RetentionDropsOldSamples(t *testing.T) {
	def := &leet.MetricDef{
		Name:       "GPU Utilization",
		Unit:       leet.UnitPercent,
		MaxY:       100,
		Percentage: true,
	}
	chart := leet.NewFrenchFriesChart(&leet.FrenchFriesChartParams{
		Width:  4,
		Height: 3,
		Def:    def,
		Now:    time.Unix(1_700_000_000, 0),
	})
	chart.SetRetention(time.Hour)

	for _, offset := range []int64{0, 1800, 7200} {
		chart.AddDataPoint("GPU 0", 1_700_000_000+offset, 50)
	}

	require.Equal(t, 1, chart.TestSampleCount())
}
