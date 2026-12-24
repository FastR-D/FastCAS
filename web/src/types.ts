export type LoginKeyStatus = {
  bound: boolean;
  hint: string;
  created_at: string | null;
  last_used_at: string | null;
};

export type Me = {
  user: { id: string; name: string; email: string; role: string };
  csrf: string;
  mfa_enabled: boolean;
  password_enabled: boolean;
  github_enabled: boolean;
  github_account: { id: number; login: string } | null;
  login_key: LoginKeyStatus;
  session: { id: string };
};
