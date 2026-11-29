import { useEffect, useRef } from 'react';
import { init, use } from 'echarts/core';
import { LineChart } from 'echarts/charts';
import { GridComponent, TooltipComponent } from 'echarts/components';
import { CanvasRenderer } from 'echarts/renderers';
use([LineChart, GridComponent, TooltipComponent, CanvasRenderer]);
export function MetricChart({
  points,
  end,
  unit,
}: {
  points: [number, number][];
  end: number;
  unit: string;
}) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const el = ref.current;
    if (!el || !points.length) return;
    const values = new Map(points),
      data = Array.from({ length: 61 }, (_, i) => {
        const ts = end - 300 + 5 * i;
        return [ts * 1000, values.get(ts) ?? null];
      });
    const chart = init(el, undefined, {
      width: el.clientWidth || 320,
      height: 150,
    });
    chart.setOption({
      animation: false,
      grid: { left: 54, right: 16, top: 12, bottom: 26 },
      tooltip: { trigger: 'axis' },
      xAxis: { type: 'time' },
      yAxis: { type: 'value' },
      series: [
        {
          type: 'line',
          name: unit,
          data,
          connectNulls: false,
          showSymbol: false,
          lineStyle: {
            color: getComputedStyle(el).getPropertyValue('--accent').trim(),
          },
        },
      ],
    });
    const ro = new ResizeObserver(() => {
      if (el.clientWidth) chart.resize();
    });
    ro.observe(el);
    return () => {
      ro.disconnect();
      chart.dispose();
    };
  }, [points, end, unit]);
  return <div ref={ref} className="metric-chart" aria-hidden="true" />;
}
