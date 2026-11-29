import type { ComponentProps } from 'react';

// Adapted from Magic UI's Animated Circular Progress Bar and Animated Gradient Text (MIT).
export function CapacityGauge({ value }: { value: number }) {
  return (
    <div
      className="capacity-gauge"
      role="meter"
      aria-label="Available host memory"
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={value}
      aria-valuetext={value + '% available'}
    >
      <svg aria-hidden="true" viewBox="0 0 100 100" fill="none" strokeWidth="8">
        <circle cx="50" cy="50" r="45" stroke="var(--accent-soft)" />
        <circle
          className="gauge-value"
          cx="50"
          cy="50"
          r="45"
          pathLength="100"
          stroke="var(--accent)"
          strokeDasharray={value + ' 100'}
          transform="rotate(-90 50 50)"
        />
      </svg>
      <strong aria-hidden="true">
        {value}%<small>available</small>
      </strong>
    </div>
  );
}

export function Wordmark() {
  return <span className="gradient-wordmark">Gridhelm</span>;
}

// Magic UI Magic Card uses pointer coordinates relative to the card for its gradient.
export function MagicCard({
  className = '',
  children,
  ...props
}: ComponentProps<'section'>) {
  return (
    <section
      {...props}
      className={'magic-card ' + className}
      onPointerMove={(event) => {
        if (event.pointerType !== 'mouse') return;
        const card = event.currentTarget;
        const bounds = card.getBoundingClientRect();
        card.style.setProperty(
          '--pointer-x',
          event.clientX - bounds.left + 'px',
        );
        card.style.setProperty(
          '--pointer-y',
          event.clientY - bounds.top + 'px',
        );
      }}
    >
      {children}
    </section>
  );
}
