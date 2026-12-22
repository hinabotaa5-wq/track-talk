// USPS state codes, plus the District of Columbia.
export const registrationStates = [
  ["AL", "Alabama"], ["AK", "Alaska"], ["AZ", "Arizona"], ["AR", "Arkansas"],
  ["CA", "California"], ["CO", "Colorado"], ["CT", "Connecticut"], ["DE", "Delaware"],
  ["DC", "District of Columbia"], ["FL", "Florida"], ["GA", "Georgia"], ["HI", "Hawaii"],
  ["ID", "Idaho"], ["IL", "Illinois"], ["IN", "Indiana"], ["IA", "Iowa"],
  ["KS", "Kansas"], ["KY", "Kentucky"], ["LA", "Louisiana"], ["ME", "Maine"],
  ["MD", "Maryland"], ["MA", "Massachusetts"], ["MI", "Michigan"], ["MN", "Minnesota"],
  ["MS", "Mississippi"], ["MO", "Missouri"], ["MT", "Montana"], ["NE", "Nebraska"],
  ["NV", "Nevada"], ["NH", "New Hampshire"], ["NJ", "New Jersey"], ["NM", "New Mexico"],
  ["NY", "New York"], ["NC", "North Carolina"], ["ND", "North Dakota"], ["OH", "Ohio"],
  ["OK", "Oklahoma"], ["OR", "Oregon"], ["PA", "Pennsylvania"], ["RI", "Rhode Island"],
  ["SC", "South Carolina"], ["SD", "South Dakota"], ["TN", "Tennessee"], ["TX", "Texas"],
  ["UT", "Utah"], ["VT", "Vermont"], ["VA", "Virginia"], ["WA", "Washington"],
  ["WV", "West Virginia"], ["WI", "Wisconsin"], ["WY", "Wyoming"],
] as const;

// 購入を受け付けていない5州（米国規約・米国プライバシー・申込みフォームの案内と同じ。変えるときは揃えて直す）。
// 登録はできるが購入はできないことを、登録の時点で知らせるのに使う（本番点検 12/22）。
export const usPurchasePausedStates: readonly string[] = ["WA", "CT", "NV", "AK", "CO"];

export const registrationTerritories = [
  ["AS", "American Samoa"], ["GU", "Guam"], ["MP", "Northern Mariana Islands"],
  ["PR", "Puerto Rico"], ["VI", "U.S. Virgin Islands"],
] as const;

const googleDeclarationKey = "tracktalk-google-jp-registration";

export function rememberGoogleJapanRegistration() {
  try {
    sessionStorage.setItem(googleDeclarationKey, String(Date.now() + 10 * 60 * 1000));
  } catch { /* Google sign-in remains available when storage is disabled. */ }
}

export function googleJapanRegistrationPending() {
  try {
    return Number(sessionStorage.getItem(googleDeclarationKey)) > Date.now();
  } catch { return false; }
}

export function clearGoogleJapanRegistration() {
  try {
    sessionStorage.removeItem(googleDeclarationKey);
  } catch { /* Storage may be disabled. */ }
}
