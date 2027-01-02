import {
  ClockIcon,
  Cog6ToothIcon,
  DocumentChartBarIcon,
  DocumentMagnifyingGlassIcon,
  HomeIcon,
  Bars3Icon,
  XMarkIcon,
  QueueListIcon,
} from "@heroicons/react/24/outline";
import classNames from "classnames";
import React, { useEffect, useState } from "react";
import { Link, useLocation } from "react-router-dom";
import logo from "../assets/logo.svg";
import ThemeToggle from "./ThemeToggle";

const COLLAPSE_KEY = "pgpt-sidebar-collapsed";

interface MenuItem {
  name: string;
  path: string;
  icon: React.ComponentType<React.SVGProps<SVGSVGElement>>;
  title: string;
}

const Sidebar: React.FC = () => {
  const [collapsed, setCollapsed] = useState(
    () => localStorage.getItem(COLLAPSE_KEY) === "1"
  );
  // Small screens: the sidebar becomes an off-canvas drawer behind a top bar.
  // The open state is tied to the history entry it was opened on, so any
  // navigation (link, Back, Forward) closes it without an effect.
  const location = useLocation();
  const [drawerKey, setDrawerKey] = useState<string | null>(null);
  const drawerOpen = drawerKey === location.key;
  const setDrawerOpen = (open: boolean) =>
    setDrawerKey(open ? location.key : null);

  // Close on Escape and lock background scroll while open.
  useEffect(() => {
    if (!drawerOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setDrawerKey(null);
    };
    document.addEventListener("keydown", onKey);
    const prev = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    return () => {
      document.removeEventListener("keydown", onKey);
      document.body.style.overflow = prev;
    };
  }, [drawerOpen]);

  const toggleSidebar = () => {
    setCollapsed((prev) => {
      localStorage.setItem(COLLAPSE_KEY, prev ? "0" : "1");
      return !prev;
    });
  };

  // OCR is the headline feature and always visible — without a configured
  // provider the page shows setup guidance instead of hiding entirely.
  const menuItems: MenuItem[] = [
    { name: "home", path: "./", icon: HomeIcon, title: "Home" },
    {
      name: "ocr",
      path: "./ocr",
      icon: DocumentMagnifyingGlassIcon,
      title: "OCR",
    },
    {
      name: "adhoc-analysis",
      path: "./adhoc-analysis",
      icon: DocumentChartBarIcon,
      title: "Ad-hoc Analysis",
    },
    { name: "history", path: "./history", icon: ClockIcon, title: "History" },
    {
      name: "workflows",
      path: "./workflows",
      icon: QueueListIcon,
      title: "AI Workflows",
    },
    {
      name: "settings",
      path: "./settings",
      icon: Cog6ToothIcon,
      title: "Settings",
    },
  ];

  const currentSegment = location.pathname.split("/").at(-1);

  const renderNav = (compact: boolean) => (
    <nav aria-label="Main" className="flex-1 overflow-y-auto p-2">
      <ul className="space-y-1">
        {menuItems.map((item) => {
          // /ocr has sub-routes (/ocr/activity) that keep the item active.
          const isActive =
            item.name === "ocr"
              ? location.pathname.includes("/ocr")
              : currentSegment === item.path.split("/").at(-1);
          const Icon = item.icon;
          return (
            <li key={item.name}>
              <Link
                to={item.path}
                onClick={() => setDrawerOpen(false)}
                aria-current={isActive ? "page" : undefined}
                aria-label={compact ? item.title : undefined}
                title={compact ? item.title : undefined}
                className={classNames(
                  "flex items-center gap-3 rounded-md px-3 py-2 text-sm transition-colors duration-150 ease-out-quart",
                  compact ? "justify-center px-2" : "max-md:py-3 max-md:text-base",
                  isActive
                    ? "bg-primary-tint font-medium text-ink"
                    : "text-muted hover:bg-surface hover:text-ink"
                )}
              >
                <Icon className="h-5 w-5 shrink-0" aria-hidden="true" />
                {!compact && <span className="truncate">{item.title}</span>}
              </Link>
            </li>
          );
        })}
      </ul>
    </nav>
  );

  const brand = (
    <span className="flex min-w-0 items-center gap-2">
      <img src={logo} alt="" className="h-7 w-7 shrink-0 object-contain" />
      <span className="truncate text-sm font-semibold">paperless-gpt</span>
    </span>
  );

  const iconButton =
    "rounded-md p-2 text-muted transition-colors duration-150 ease-out-quart hover:bg-surface hover:text-ink";

  return (
    <>
      {/* Mobile top bar */}
      <header className="flex h-14 shrink-0 items-center gap-2 border-b border-line bg-surface-2 px-2 md:hidden">
        <button
          type="button"
          onClick={() => setDrawerOpen(true)}
          aria-label="Open menu"
          aria-expanded={drawerOpen}
          aria-controls="mobile-nav"
          className={iconButton}
        >
          <Bars3Icon className="h-6 w-6" aria-hidden="true" />
        </button>
        {brand}
      </header>

      {/* Mobile drawer: mounted only while open, so its links never duplicate
          the desktop nav (for screen readers and locators alike). */}
      {drawerOpen && (
      <div className="fixed inset-0 z-40 md:hidden">
        <div
          className="absolute inset-0 bg-black/40"
          onClick={() => setDrawerOpen(false)}
        />
        <div
          id="mobile-nav"
          role="dialog"
          aria-modal="true"
          aria-label="Menu"
          className="absolute inset-y-0 left-0 flex w-72 max-w-[85vw] flex-col border-r border-line bg-surface-2 shadow-xl"
        >
          <div className="flex h-14 items-center justify-between border-b border-line px-3">
            {brand}
            <button
              type="button"
              onClick={() => setDrawerOpen(false)}
              aria-label="Close menu"
              className={iconButton}
            >
              <XMarkIcon className="h-6 w-6" aria-hidden="true" />
            </button>
          </div>
          {renderNav(false)}
          <div className="border-t border-line p-2">
            <ThemeToggle showLabel />
          </div>
        </div>
      </div>
      )}

      {/* Desktop sidebar */}
      <div
        className={classNames(
          "hidden shrink-0 flex-col border-r border-line bg-surface-2 md:flex",
          collapsed ? "w-16" : "w-60"
        )}
      >
        <div
          className={classNames(
            "flex h-14 items-center border-b border-line px-3",
            collapsed ? "justify-center" : "justify-between"
          )}
        >
          {!collapsed && brand}
          <button
            type="button"
            onClick={toggleSidebar}
            aria-label={collapsed ? "Expand sidebar" : "Collapse sidebar"}
            aria-expanded={!collapsed}
            title={collapsed ? "Expand sidebar" : "Collapse sidebar"}
            className={iconButton}
          >
            <Bars3Icon className="h-5 w-5" aria-hidden="true" />
          </button>
        </div>
        {renderNav(collapsed)}
        <div className="border-t border-line p-2">
          <ThemeToggle showLabel={!collapsed} />
        </div>
      </div>
    </>
  );
};

export default Sidebar;
