// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

import React from "react";
import { SearchIcon } from "./Icons";

interface SearchBarProps {
  inputRef: React.RefObject<HTMLInputElement | null>;
  value: string;
  placeholder?: string;
  onChange: (value: string) => void;
}

const DEFAULT_PLACEHOLDER = "Search port (:3000), name, pid:, cmd:…";
const SEARCH_TOOLTIP =
  "Search by port (:3000, 127.0.0.1:3000), name, tag, container, or prefix: port:, pid:, proc:, tag:, container:, cmd:, addr:";

export const SearchBar: React.FC<SearchBarProps> = ({
  inputRef,
  value,
  placeholder = DEFAULT_PLACEHOLDER,
  onChange,
}) => {
  return (
    <div className="pk-search-wrap">
      <div className="pk-search-box">
        <span className="pk-search-icon">
          <SearchIcon size={13} />
        </span>
        <input
          ref={inputRef}
          type="text"
          className="pk-search-input"
          value={value}
          onChange={(e) => onChange(e.target.value)}
          placeholder={placeholder}
          title={SEARCH_TOOLTIP}
          aria-label="Filter active ports"
          maxLength={256}
          spellCheck={false}
          autoComplete="off"
        />
        {value ? (
          <button
            type="button"
            className="pk-search-clear"
            onClick={() => onChange("")}
            title="Clear search (Esc)"
            aria-label="Clear search"
          >
            ×
          </button>
        ) : (
          <span className="pk-kbd-hint mono" aria-hidden="true">
            /
          </span>
        )}
      </div>
    </div>
  );
};
