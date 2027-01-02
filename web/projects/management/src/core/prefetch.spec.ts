import { Component } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { Prefetch } from './prefetch';

@Component({ imports: [Prefetch], template: `<a href="#" (fpPrefetch)="count = count + 1">docs</a>` })
class Host {
  count = 0;
}

describe('Prefetch', () => {
  beforeEach(() => void vi.useFakeTimers());
  afterEach(() => void vi.useRealTimers());

  it('waits for the pointer to rest, and not for a press', () => {
    const fixture = TestBed.createComponent(Host);
    fixture.detectChanges();
    const host = fixture.componentInstance;
    const link = fixture.nativeElement.querySelector('a') as HTMLElement;
    const send = (type: string) => link.dispatchEvent(new Event(type));
    send('pointerenter');
    send('pointerleave');
    vi.advanceTimersByTime(1000);
    expect(host.count).toBe(0);
    send('pointerenter');
    vi.advanceTimersByTime(1000);
    expect(host.count).toBe(1);
    send('focus');
    send('pointerdown');
    vi.advanceTimersByTime(1000);
    expect(host.count).toBe(2);
    send('pointerenter');
    fixture.destroy();
    vi.advanceTimersByTime(1000);
    expect(host.count).toBe(2);
  });
});
