// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

import React from "react";
import { SearchIcon } from "./Icons";

interface SearchBarProps {
  inputRef: React.RefObject<HTMLInputElement | null>;
  value: string;
  placeholder: string;
  onChange: (value: string) => void;
}

export const SearchBar: React.FC<SearchBarProps> = ({
  inputRef,
  value,
  placeholder,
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
          aria-label="Filter active ports"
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
