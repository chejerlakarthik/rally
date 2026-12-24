import { useEffect, useState } from 'react';
import { Moon, Sun } from 'lucide-react';

const key = 'rally-theme';

function applyTheme(dark: boolean) {
  document.documentElement.classList.toggle('dark', dark);
  document.querySelector('meta[name="theme-color"]')?.setAttribute('content', dark ? '#020617' : '#0891b2');
}

export default function ThemeSwitch() {
  const [dark, setDark] = useState(() => document.documentElement.classList.contains('dark'));

  useEffect(() => {
    function sync(event: StorageEvent) {
      if (event.storageArea !== localStorage || (event.key !== key && event.key !== null)) return;
      const enabled = event.newValue !== 'light';
      applyTheme(enabled);
      setDark(enabled);
    }
    window.addEventListener('storage', sync);
    return () => window.removeEventListener('storage', sync);
  }, []);

  function toggle() {
    const enabled = !dark;
    applyTheme(enabled);
    setDark(enabled);
    try {
      localStorage.setItem(key, enabled ? 'dark' : 'light');
    } catch {
      // The current page still supports the switch when storage is unavailable.
    }
  }

  const Icon = dark ? Moon : Sun;
  return (
    <button type="button" role="switch" aria-label="Dark mode" aria-checked={dark}
      title="Dark mode" onClick={toggle} className="ml-auto inline-flex min-h-11 shrink-0 items-center rounded-full">
      <span aria-hidden="true" className={`flex h-6 w-11 items-center rounded-full p-0.5 ${dark ? 'bg-primary-700' : 'bg-slate-500'}`}>
        <span className={`flex h-5 w-5 items-center justify-center rounded-full bg-[#fff] text-[#334155] motion-safe:transition-transform ${dark ? 'translate-x-5' : ''}`}>
          <Icon size={14} />
        </span>
      </span>
    </button>
  );
}
